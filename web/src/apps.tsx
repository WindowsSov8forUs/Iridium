// What 管理 (manage.tsx) takes of the old 应用管理: adding a computer (its join line), a computer's
// folders, a login's passkeys, renaming in place, removing, and the helpers they share. 配对's
// requests and a grant's wait as cards (confirms.tsx). No TOKEN is handed out here.
import { Menu } from "@base-ui/react/menu";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useQuery } from "./api/query";
import {
  Check,
  ChevronLeft,
  EyeOff,
  Folder,
  HardDrive,
  Laptop,
  LoaderCircle,
  Monitor,
  MonitorSmartphone,
  Plus,
  Smartphone,
  Trash2,
  X,
  type LucideIcon } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { ApiError, api, queryClient } from "./api/client";
import type {
  App,
  Computer,
  Device,
  Login,
  ComputerGrant,
  Passkey,
  SetOwner } from "./api/types.gen";
import { useApps } from "./data";
import { selfNode } from "./who";
import { t, useLang } from "./i18n";
import { Code } from "./chat/hl";
import { Crop } from "./profile";
import { Disc, ItemRow } from "./itemrow";
import { Field } from "./rows";
import { errText, nameError, toast, toasts } from "./toast";
import { AGENTS as AGENT_MARKS, ago, CopyKey, IconKey, own, Switch, Tip, useLongPress, useMenuAt, usePointAnchor, fine, SureKey, MenuPortal, MENU_ROW } from "./ui";
import { MenuItems, type MenuItem } from "./sidebar";

export const systems: Record<string, string> = {
  windows: "Windows",
  darwin: "macOS",
  linux: "Linux",
};


/** A computer's agents that have a mark (Iridium's own computer alone has any). */
export const marked = (m: Computer) =>
  m.agents.filter((a) => (AGENT_MARKS as string[]).includes(a.agent));

export const clock = (ms: number) =>
  new Date(ms).toLocaleTimeString(document.documentElement.lang || undefined, {
    hour: "2-digit",
    minute: "2-digit",
  });


/** A person of this node: a login of its own app, its node's ID (docs/node.md "身份"). */
export const ofWeb = (l: Login) => l.app === selfNode();

/** A computer's system, as its join line is written: macOS and Linux one (sh), Windows another. */
export type JoinOS = "unix" | "win";

/** ir's words for joining at with a join code (docs/exec.md "接入码"): the one entry the line
 *  ends in; proxy: the downloads through this Iridium, not GitHub. */
export function joinArgs(at: string, code: string, proxy = false): string[] {
  return ["computer", at, code, ...(proxy ? ["--proxy"] : [])];
}

/** A word of sh or PowerShell: as it is when it is plain, else in single quotes. */
function word(os: JoinOS, w: string): string {
  if (/^[A-Za-z0-9_@%+=:,./~-]+$/.test(w)) return w;
  return os === "win"
    ? `'${w.replace(/'/g, "''")}'`
    : `'${w.replace(/'/g, `'\\''`)}'`;
}

/** Where the install script is (internal/joinscript): GitHub's latest release (recommended), or
 *  this Iridium's, whose downloads come through it (proxy). */
export const INSTALL_SH =
  "https://github.com/kumoSleeping/Iridium/releases/latest/download/install.sh";
export const INSTALL_PS1 =
  "https://github.com/kumoSleeping/Iridium/releases/latest/download/install.ps1";

/** The line for a computer without ir: the install script, then ir with args. Windows: from cmd or
 *  PowerShell alike. */
export function installLine(
  os: JoinOS,
  at: string,
  args: string[],
  proxy = false,
): string {
  const url =
    os === "win"
      ? proxy
        ? `'${at}/install.ps1?proxy'`
        : INSTALL_PS1
      : proxy
        ? `'${at}/install?proxy'`
        : INSTALL_SH;
  const rest = args.map((a) => word(os, a)).join(" ");
  return os === "win"
    ? `powershell -c "& ([scriptblock]::Create((irm ${url}))) ${rest}"`
    : `curl -fsSL ${url} | sh -s -- ${rest}`;
}

/** The line for a computer that has ir. */
export function irLine(os: JoinOS, at: string, code: string, proxy = false): string {
  return ["ir", ...joinArgs(at, code, proxy)].map((w) => word(os, w)).join(" ");
}

export type ConnectOptions = {
  service?: boolean;
  shell?: boolean;
  name?: string;
};

/** Single-user native script line (connect.sh on macOS/Linux, connect.ps1 on Windows). */
export function connectLine(
  os: JoinOS,
  at: string,
  code: string,
  opts: boolean | ConnectOptions = true,
): string {
  const o: ConnectOptions = typeof opts === "boolean" ? { service: opts } : opts;
  const base = at.replace(/\/+$/, "");
  const url = os === "win" ? `${base}/connect.ps1` : `${base}/connect.sh`;
  const extras: string[] = [];
  if (o.service === false) extras.push("--no-service");
  if (o.shell === false) extras.push("--no-shell");
  const name = o.name?.trim();
  if (name) extras.push("--name", word(os, name));
  const tail = extras.length ? " " + extras.join(" ") : "";
  return os === "win"
    ? `powershell -c "& ([scriptblock]::Create((irm ${word(os, url)}))) ${word(os, base)} ${word(os, code)}${tail}"`
    : `curl -fsSL ${word(os, url)} | sh -s -- ${word(os, base)} ${word(os, code)}${tail}`;
}

/** A join code of this Iridium for the caller (POST /v1/internal/computers/code): asked for
 *  ahead of the page that shows it (joinCodeAhead), again before it runs out, and once it was
 *  used (a computer came). */
export const joinCodeQ = { queryKey: ["joincode"], queryFn: () => api.joinCode(), staleTime: 8 * 60_000, refetchInterval: 8 * 60_000, gcTime: 8 * 60_000 };
export const joinCodeAhead = () => void queryClient.prefetchQuery(joinCodeQ);

/** Personal computer script connector: configurable options and single-user commands for
 *  macOS/Linux and Windows rendered together in settings-group cards on one page. */
export function AddComputer({ onBack }: { onBack?: () => void }) {
  const qc = useQueryClient();
  const [service, setService] = useState(true);
  const [shell, setShell] = useState(true);
  const [name, setName] = useState("");
  const at = location.origin;
  const code = useQuery(joinCodeQ).data?.code ?? "";
  // A computer came (or went): the code may be spent, a new one for the next.
  const n = useApps().data?.apps.length;
  const was = useRef(n);
  useEffect(() => {
    if (was.current !== undefined && n !== undefined && n !== was.current) void qc.invalidateQueries({ queryKey: ["joincode"] });
    was.current = n;
  }, [n, qc]);
  const opts: ConnectOptions = { service, shell, name };
  const unixLine = connectLine("unix", at, code, opts);
  const winLine = connectLine("win", at, code, opts);
  const body = (
    <div className="flex flex-col">
      <section className="flex flex-col py-2">
        <span className="px-2 pb-1.5 text-[11px] font-medium leading-4 text-ink-3">{t("apps.options")}</span>
        <div className="settings-group flex flex-col px-1 py-0.5">
          <Field label={t("apps.registerService")}>
            <Switch on={service} onChange={setService} label={t("apps.registerService")} />
          </Field>
          <Field label={t("apps.shell")}>
            <Switch on={shell} onChange={setShell} label={t("apps.shell")} />
          </Field>
          <Field label={t("term.name")}>
            <input
              type="text"
              value={name}
              maxLength={12}
              placeholder={t("apps.namePlaceholder")}
              onChange={(e) => setName(e.target.value)}
              aria-label={t("term.name")}
              className="no-ring h-8 w-full max-w-44 min-w-0 rounded-md g-field px-2.5 text-sm text-ink placeholder:text-ink-3"
            />
          </Field>
        </div>
        <p className="m-0 px-2 pt-1.5 text-xs leading-5 text-ink-3">
          {service ? t("apps.registerServiceOn") : t("apps.registerServiceOff")}
        </p>
      </section>

      <section className="flex flex-col py-2">
        <span className="px-2 pb-1.5 text-[11px] font-medium leading-4 text-ink-3">{t("apps.connectScript")}</span>
        <div className="flex flex-col gap-3">
          <div className="settings-group flex flex-col px-1 py-0.5">
            <Field label="macOS / Linux">
              <CopyKey text={unixLine} />
            </Field>
            <Line text={unixLine} lang="sh" />
          </div>
          <div className="settings-group flex flex-col px-1 py-0.5">
            <Field label="Windows">
              <CopyKey text={winLine} />
            </Field>
            <Line text={winLine} lang="powershell" />
          </div>
        </div>
        <p className="m-0 px-2 pt-1.5 text-xs leading-5 text-ink-3">{t("apps.connectHint")}</p>
      </section>
    </div>
  );
  if (!onBack) return body;
  return (
    <Page title={t("apps.addComputer")} onBack={onBack} backLabel={t("manage.computers")}>
      <div className="px-2">{body}</div>
    </Page>
  );
}

/** A command block inside a settings-group card, wrapped so the full line stays readable. */
function Line({ text, lang }: { text: string; lang: string }) {
  return (
    <pre className="m-0 px-2.5 pt-0.5 pb-2.5 font-mono text-[length:calc(12.5px*var(--s))] leading-5 break-all whitespace-pre-wrap select-all text-ink">
      <code>
        <Code text={text} lang={lang} />
      </code>
    </pre>
  );
}

/** A page of 设置: its header (back, title, its key) and its scrolling body. */
function Page({
  title,
  onBack,
  backLabel,
  busy,
  right,
  children,
}: {
  title: string;
  onBack: () => void;
  backLabel: string;
  busy?: boolean;
  right?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="flex h-full min-h-0 flex-col">
      <header className="flex h-10.5 shrink-0 items-center gap-1 px-1.5 pt-1.5">
        <IconKey
          label={backLabel}
          onClick={onBack}
          tipSide="bottom"
          className="size-7"
        >
          <ChevronLeft size={16} />
        </IconKey>
        <h1 className="m-0 min-w-0 flex-1 truncate text-base font-semibold">
          {title}
        </h1>
        {busy && <LoaderCircle size={14} className="animate-spin text-ink-4" />}
        {right}
      </header>
      <div className="no-bar min-h-0 flex-1 overflow-y-auto pt-2 pb-4">
        <div className="flex flex-col gap-5 px-3">{children}</div>
      </div>
    </div>
  );
}

/** Makes computer id the caller's (or o's), or nobody's. */
export async function setOwner(qc: QueryClient, id: string, o: SetOwner) {
  try {
    await api.setOwner(id, o);
    void qc.invalidateQueries({ queryKey: ["apps"] });
  } catch (e) {
    toast(t("err.action"), { error: true, description: errText(e) });
  }
}

/** Change only the grants edited here. Other logins may be outside this viewer's list. */
export async function shareComputer(qc: QueryClient, app: App, node: string, picked: string[]) {
  const before = new Set(app.users);
  const after = new Set(picked);
  const changes = [...new Set([...before, ...after])].filter((id) => before.has(id) !== after.has(id));
  const results = await Promise.allSettled(changes.map((id) => {
    const who = `${node}/${id}`;
    return after.has(id) ? api.setAccess(app.id, who, { bash: true }) : api.revokeAccess(app.id, who);
  }));
  const failed = results.find((r) => r.status === "rejected");
  if (failed) toast(t("err.action"), { error: true, description: errText(failed.reason) });
  void qc.invalidateQueries({ queryKey: ["apps"] });
}

/** Asks computer a's for g (api.grantMachine): anything more is confirmed at its terminal, which
 *  the toast says while it waits; true once given. */
export function useGrant(a: App) {
  const qc = useQueryClient();
  return async (g: ComputerGrant) => {
    const m = a.computer;
    const more = g.shell === true || (g.only ? widerRoots(m?.roots ?? [], g.roots ?? [], m?.sep) : !!g.roots?.length);
    const waiting = more
      ? toast(t("grant.waiting", { name: a.name }), { timeout: 90000 })
      : "";
    try {
      await api.grantMachine(a.id, g);
      void qc.invalidateQueries({ queryKey: ["apps"] });
      if (more) toast(t("grant.done"));
      return true;
    } catch (e) {
      const code =
        e instanceof ApiError
          ? (e.body as { code?: string } | undefined)?.code
          : undefined;
      toast(
        code === "declined"
          ? t("grant.declined", { name: a.name })
          : code === "no_grant"
            ? t("grant.noGrant", { name: a.name })
            : code === "offline"
              ? t("new.offline", { name: a.name })
              : t("err.action"),
        { error: true, description: code ? undefined : errText(e) },
      );
      return false;
    } finally {
      if (waiting) toasts.close(waiting);
    }
  };
}

/** Whether folders next are wider than now (none: all of them) for a computer whose paths are
 *  split by sep: asked at its terminal. */
export function widerRoots(now: string[], next: string[], sep = "/"): boolean {
  if (!now.length) return false;
  if (!next.length) return true;
  return next.some((r) => !now.some((o) => r === o || r.startsWith(o.endsWith(sep) ? o : o + sep)));
}

/** 目录 of a computer, unfolded under its line for who may change it (its owner, who manages):
 *  全部文件夹, or the folders it serves, each taken off but the last; a whole path there added.
 *  Narrower at once; wider (a folder more, all of them) confirmed at that computer. */
export function ComputerFolders({ a, m, grant }: { a: App; m: Computer; grant: (g: ComputerGrant) => Promise<boolean> }) {
  const roots = m.roots ?? [];
  const [path, setPath] = useState("");
  const [busy, setBusy] = useState(false);
  const set = async (next: string[]) => {
    if (busy) return false;
    setBusy(true);
    const ok = await grant({ roots: next, only: true });
    setBusy(false);
    return ok;
  };
  const add = async () => {
    const p = path.trim();
    if (p && (await set([...roots, p]))) setPath("");
  };
  return (
    <div className="flex flex-col">
      <ItemRow
        id={`roots-all:${a.id}`}
        face={<Disc><HardDrive size={18} /></Disc>}
        name={<span className="truncate">{t("grant.allFolders")}</span>}
        end={!roots.length && <Check size={16} className="mr-1 text-ink-2" aria-label={t("grant.allFolders")} />}
        onClick={roots.length ? () => void set([]) : undefined}
      />
      {roots.map((r) => (
        <ItemRow
          key={r}
          id={`root:${a.id}:${r}`}
          face={<Disc><Folder size={18} /></Disc>}
          name={<span className="truncate font-mono text-[length:calc(13px*var(--s))]">{r}</span>}
          end={
            roots.length > 1 && (
              <IconKey label={t("grant.takeOff")} onClick={() => void set(roots.filter((x) => x !== r))} className="size-7">
                <X size={15} />
              </IconKey>
            )
          }
        />
      ))}
      <div className="flex min-h-11 items-center gap-2 px-2">
        <input
          autoFocus={fine()}
          value={path}
          disabled={busy}
          placeholder={m.home ? `${m.home}${m.sep || "/"}…` : t("grant.folderPath")}
          aria-label={t("grant.folderPath")}
          onChange={(e) => setPath(e.target.value)}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing) return;
            if (e.key === "Enter") void add();
          }}
          className="no-ring h-8 w-full min-w-0 flex-1 rounded-md g-field px-2 font-mono text-[length:calc(13px*var(--s))] select-text placeholder:text-ink-3"
        />
        <IconKey label={t("grant.addFolder")} onClick={() => void add()} disabled={busy || !path.trim()} className="size-8 shrink-0">
          {busy ? <LoaderCircle size={15} className="animate-spin" /> : <Plus size={16} />}
        </IconKey>
      </div>
    </div>
  );
}

/** A row's menu, at the pointer on a right click, under the row on a long press. */
export function useRowMenu() {
  const [at, setAt] = useMenuAt();
  const box = useRef<HTMLDivElement>(null);
  const lp = useLongPress(() => {
    const r = box.current?.getBoundingClientRect();
    if (r) setAt({ x: r.left + 16, y: r.bottom });
  });
  const anchor = usePointAnchor(at);
  return {
    at,
    on: {
      ref: box,
      ...lp,
      onContextMenu: (e: React.MouseEvent) =>
        !lp.onContextMenu(e) &&
        own(e) &&
        (e.preventDefault(), setAt({ x: e.clientX, y: e.clientY })),
    },
    menu: (items: MenuItem[]) => (
      <Menu.Root open={at !== null} onOpenChange={(o) => !o && setAt(null)}>
        <MenuPortal>
          <Menu.Positioner
            anchor={anchor}
            side="bottom"
            align="start"
            sideOffset={4}
            collisionPadding={8}
            className="z-50"
          >
            <MenuItems items={items} />
          </Menu.Positioner>
        </MenuPortal>
      </Menu.Root>
    ),
  };
}

/** A new face for app or login id: a picture chosen, cropped in place under the row, saved. */
/** A face picked from a file, cropped in place (Crop), and given to upload; the one implementation
 *  of changing a face (docs/前端设计规范.md "点头像就是换头像"). */
export function useFacePick(
  upload: (b: Blob) => Promise<unknown>,
  label = t("term.avatar"),
) {
  const [picture, setPicture] = useState<string | null>(null);
  const file = useRef<HTMLInputElement>(null);
  const take = useRef<(() => Promise<Blob | null>) | null>(null);
  const drop = () =>
    setPicture((old) => (old && URL.revokeObjectURL(old), null));
  const save = async (blob: Blob) => {
    try {
      await upload(blob);
      drop();
    } catch (e) {
      toast(label, { error: true, description: errText(e) });
    }
  };
  return {
    open: () => file.current?.click(),
    /** A picture still being cropped, taken as it is framed and given to upload, as 完成 would;
     *  its blob (none open: null). For a form sent before 完成 (kumo, 2026-12-04: 新建's face was
     *  lost so). */
    finish: async (): Promise<Blob | null> => {
      const b = picture ? await take.current?.() : null;
      if (b) await save(b);
      return b ?? null;
    },
    input: (
      <input
        ref={file}
        type="file"
        accept="image/*"
        hidden
        onChange={(e) => {
          const f = e.target.files?.[0];
          if (f)
            setPicture(
              (old) => (
                old && URL.revokeObjectURL(old),
                URL.createObjectURL(f)
              ),
            );
          e.target.value = "";
        }}
      />
    ),
    crop: picture && (
      <div className="g-fade flex justify-center py-2">
        <Crop src={picture} onCancel={drop} onDone={(b) => void save(b)} take={take} />
      </div>
    ),
  };
}

/** Removes app, a person's login or invite id; false if it failed. */
export async function revoke(qc: QueryClient, id: string, name: string) {
  let ok = true;
  try {
    await api.revoke(id);
    toast(t("term.revoked", { name }));
  } catch (e) {
    ok = false;
    toast(t("err.revoke"), { error: true, description: errText(e) });
  }
  await qc.invalidateQueries({ queryKey: ["apps"] });
  return ok;
}

/** The marks of the devices a browser of 网页 is on (api.Device); "none" shows none. */
export const DEVICE_MARKS: Record<Device, LucideIcon> = {
  computer: Monitor,
  laptop: Laptop,
  phone: Smartphone,
  none: EyeOff,
};
const DEVICE_CHOICES: Device[] = ["computer", "laptop", "phone", "none"];

/** A login's avatar's corner: the device it was last on (its browser's passkey's). */
export const deviceBadge = (d?: Device) =>
  d && d !== "none"
    ? { badge: DEVICE_MARKS[d], badgeLabel: t(`device.${d}`) }
    : {};

/** A day as "11-10". */
const day = (ms: number) => {
  const d = new Date(ms);
  return `${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
};

/** A login's passkeys, one per device (docs/web.md "Passkey"): each its device's mark (pressed, a
 *  menu to set it, or 自动: by the browser), when made and last used, its ✕ (not the last one's: a
 *  login keeps one; remove the login instead). + top right: a one-time link that adds one, shown
 *  once here; a link not used yet is a row of its own till it is. */
/** A login's passkeys, asked for ahead by whatever shows their count. */
export const passkeysQ = (id: string) => ({ queryKey: ["passkeys", id], queryFn: () => api.passkeys(id) });

import { usePasskeyFlow } from "./passkeyflow";

/** A login's passkeys and the links waiting for a new device; add: a link for one more. */
export function usePasskeys(login: Login) {
  const qc = useQueryClient();
  const q = useQuery(passkeysQ(login.id));
  const changed = () => {
    void qc.invalidateQueries({ queryKey: ["passkeys", login.id] });
    void qc.invalidateQueries({ queryKey: ["apps"] });
  };
  const flow = usePasskeyFlow(
    login.id,
    () => {
      toast(t("passkey.bound"));
      changed();
    },
    { onError: (description) => toast(t("passkey.add"), { error: true, description }) },
  );
  return { q, changed, add: flow.bind, busy: flow.busy, waiting: flow.waiting };
}

/** The rows of a login's passkeys (a new device's link is the devices', devices.tsx). */
export function PasskeyList({ login }: { login: Login }) {
  useLang();
  const { q, changed } = usePasskeys(login);
  const keys = q.data?.passkeys ?? [];
  return (
    <>
      {q.isError && <p className="m-0 text-sm text-ink-3">{errText(q.error)}</p>}
      <section className="flex flex-col">
        {keys.map((k) => (
          <PasskeyRow key={k.id} login={login.id} k={k} changed={changed} />
        ))}
      </section>
    </>
  );
}

export function PasskeysPage({ login, onBack }: { login: Login; onBack: () => void }) {
  useLang();
  const { q, add } = usePasskeys(login);
  return (
    <Page
      title={t("passkey.title", { name: login.name })}
      onBack={onBack}
      backLabel={t("manage.members")}
      busy={q.isFetching}
      right={
        <IconKey label={t("passkey.add")} onClick={() => void add()} tipSide="bottom" className="size-7">
          <Plus size={16} />
        </IconKey>
      }
    >
      <PasskeyList login={login} />
    </Page>
  );
}

function PasskeyRow({
  login,
  k,
  changed,
}: {
  login: string;
  k: Passkey;
  changed: () => void;
}) {
  const Mark = DEVICE_MARKS[k.device] ?? Monitor;
  const set = async (d: Device | "") => {
    try {
      await api.passkeyDevice(login, k.id, d);
      changed();
    } catch (e) {
      toast(t("passkey.device"), { error: true, description: errText(e) });
    }
  };
  const remove = async () => {
    try {
      await api.removePasskey(login, k.id);
      toast(t("passkey.removed", { name: k.name }));
      changed();
    } catch (e) {
      toast(t("passkey.remove"), { error: true, description: errText(e) });
    }
  };
  const chosen: Device | "" = k.auto ? "" : k.device;
  const item = (
    d: Device | "",
    Icon: LucideIcon,
    label: string,
    hint?: string,
  ) => (
    <Menu.Item
      key={d || "auto"}
      onClick={() => void set(d)}
      className={MENU_ROW}
    >
      <Icon size={15} className="shrink-0 text-ink-2" />
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate">{label}</span>
        {hint && <span className="text-xs text-ink-3">{hint}</span>}
      </span>
      {chosen === d && <Check size={15} className="shrink-0" />}
    </Menu.Item>
  );
  // As the other rows of a login's detail (itemrow.tsx): its face the device's mark on a disc,
  // pressed a menu to set it.
  const face = (
    <Menu.Root>
      <Tip label={`${t("passkey.device")}  ${k.auto ? t("passkey.auto") : t(`device.${k.device}`)}`}>
        <Menu.Trigger
          aria-label={t("passkey.device")}
          className="g-press g-disc grid size-9 shrink-0 place-items-center rounded-full text-ink-2 outline-none hover:g-picked focus-visible:ring-2 focus-visible:ring-edge data-popup-open:g-picked data-popup-open:text-ink"
        >
          <Mark size={18} />
        </Menu.Trigger>
      </Tip>
      <MenuPortal>
        <Menu.Positioner side="bottom" align="start" sideOffset={4} collisionPadding={8} className="z-50">
          <Menu.Popup finalFocus={false} className="g-unfold glass thick float max-w-[calc(100vw-16px)] min-w-48 rounded-lg p-1.5 text-ink outline-none">
            <div className="flex flex-col">
              {item("", MonitorSmartphone, t("passkey.auto"), t("passkey.autoHint"))}
              <div className="mx-2 my-1 border-t border-edge" />
              {DEVICE_CHOICES.map((d) => item(d, DEVICE_MARKS[d], t(`device.${d}`)))}
            </div>
          </Menu.Popup>
        </Menu.Positioner>
      </MenuPortal>
    </Menu.Root>
  );
  return (
    <ItemRow
      id={`passkey:${k.id}`}
      face={face}
      name={
        <>
          <span className="truncate">{k.name}</span>
          {k.current && <span className="shrink-0 text-xs text-ink-3">{t("term.this")}</span>}
          {k.auto && <span className="shrink-0 rounded-sm g-tag px-1 text-[length:calc(11px*var(--s))] leading-4 text-ink-2">{t("passkey.auto")}</span>}
        </>
      }
      line={`${t("passkey.made", { date: day(k.createdAt) })}  ${t("passkey.used", { ago: ago(k.lastUsedAt) })}`}
      end={
        <SureKey label={t("passkey.remove")} sure={t("term.revokeSure")} run={() => void remove()} className="size-7">
          <Trash2 size={14} />
        </SureKey>
      }
    />
  );
}

/** The name in place, chosen whole: Enter or leaving saves it, Escape keeps the old one. */
/** self: one's own name, by its own profile (PUT me/profile: a guest's too). */
export function Rename({
  id,
  name: was,
  done,
  self,
}: {
  id: string;
  name: string;
  done: () => void;
  self?: boolean;
}) {
  const qc = useQueryClient();
  const [name, setName] = useState(was);
  const gone = useRef(false);
  const save = async () => {
    if (gone.current) return;
    gone.current = true;
    const to = name.trim();
    done();
    if (!to || to === was) return;
    try {
      await api.profile({ name: to }, self ? undefined : id);
      void qc.invalidateQueries({ queryKey: ["apps"] });
      if (self) void qc.invalidateQueries({ queryKey: ["me"] });
    } catch (e) {
      toast(t("term.renameIt"), { error: true, description: nameError(e) });
    }
  };
  return (
    <input
      autoFocus
      value={name}
      maxLength={12}
      aria-label={t("term.rename")}
      onFocus={(e) => e.currentTarget.select()}
      onChange={(e) => setName(e.target.value)}
      onBlur={() => void save()}
      onKeyDown={(e) => {
        if (e.nativeEvent.isComposing) return;
        if (e.key === "Enter") e.currentTarget.blur();
        if (e.key === "Escape") ((gone.current = true), done());
      }}
      className="no-ring h-7 w-36 min-w-0 rounded-md g-field px-2 text-base font-medium select-text"
    />
  );
}
