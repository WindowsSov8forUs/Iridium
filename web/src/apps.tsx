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
  Apps,
  Computer,
  Device,
  Login,
  ComputerGrant,
  Passkey,
  SetOwner } from "./api/types.gen";
import { useApps } from "./data";
import { t, useLang } from "./i18n";
import { Code } from "./chat/hl";
import { Segmented } from "./me";
import { Crop } from "./profile";
import { Disc, ItemRow } from "./itemrow";
import { Field, Group, Item, Unfold } from "./rows";
import { errText, nameError, toast, toasts } from "./toast";
import { AGENTS as AGENT_MARKS, ago, Avatar, CopyKey, IconKey, own, Switch, Tip, useLongPress, useMenuAt, usePointAnchor, fine, SureKey, MenuPortal, MENU_ROW } from "./ui";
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


/** A login of ir_web (its logins come with app "" from before 0.2's other apps, or "ir_web"). */
export const ofWeb = (l: Login) => !l.app || l.app === "ir_web";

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

/** A join code of this Iridium for the caller (POST /v1/internal/computers/code): asked for
 *  ahead of the page that shows it (joinCodeAhead), again before it runs out, and once it was
 *  used (a computer came). */
export const joinCodeQ = { queryKey: ["joincode"], queryFn: () => api.joinCode(), staleTime: 8 * 60_000, refetchInterval: 8 * 60_000, gcTime: 8 * 60_000 };
export const joinCodeAhead = () => void queryClient.prefetchQuery(joinCodeQ);

/** 添加电脑, a page: the line to run on the computer, for its system; in it a code made for who
 *  reads this, by which that computer is theirs at once (kumo, 2026-12-04: no options, no
 *  pairing card). Two lines, each with its copy key in its title's row, one line high, scrolled
 *  sideways (to its end at first): for a computer without ir (the install script, then ir) and
 *  for one with it. What that computer may do is set on its own detail afterwards. */
/** onBack none: drawn in place (the settings' 添加电脑 unfolding), no page of its own. */
export function AddComputer({ onBack }: { onBack?: () => void }) {
  const qc = useQueryClient();
  const [os, setOs] = useState<JoinOS>(
    /Win/.test(navigator.platform) ? "win" : "unix",
  );
  const [proxy, setProxy] = useState(false);
  const at = location.origin;
  const code = useQuery(joinCodeQ).data?.code ?? "";
  // A computer came (or went): the code may be spent, a new one for the next.
  const n = useApps().data?.apps.length;
  const was = useRef(n);
  useEffect(() => {
    if (was.current !== undefined && n !== undefined && n !== was.current) void qc.invalidateQueries({ queryKey: ["joincode"] });
    was.current = n;
  }, [n, qc]);
  const system = (v: JoinOS, label: string) => ({
    v,
    label,
    icon: <span className="px-1 text-xs">{label}</span>,
  });
  const line = installLine(os, at, joinArgs(at, code, proxy), proxy);
  const has = irLine(os, at, code, proxy);
  const body = (
    <>
      <Segmented
        label={t("apps.system")}
        value={os}
        onChange={(v) => setOs(v as JoinOS)}
        items={[system("unix", "macOS / Linux"), system("win", "Windows")]}
      />
      <div className="flex flex-col">
        <Item label={t("apps.joinProxy")}>
          <Switch label={t("apps.joinProxy")} on={proxy} onChange={setProxy} />
        </Item>
      </div>
      <Group title={t("apps.joinLine")} action={<CopyKey text={line} />}>
        <Line text={line} lang={os === "win" ? "powershell" : "sh"} />
      </Group>
      <Group title={t("apps.joinHasIr")} action={<CopyKey text={has} />}>
        <Line text={has} lang={os === "win" ? "powershell" : "sh"} />
      </Group>
    </>
  );
  if (!onBack) return <div className="flex flex-col gap-5 px-2 pt-1 pb-2">{body}</div>;
  return (
    <Page title={t("apps.addComputer")} onBack={onBack} backLabel={t("manage.computers")}>
      {body}
    </Page>
  );
}

/** A command on one line, scrolled to its end: where the lines differ (the flags, the address). */
function Line({ text, lang }: { text: string; lang: string }) {
  // The whole line, wrapped where it does not fit (kumo, 2026-12-08: only its tail was in sight).
  return (
    <pre className="m-0 shadow-[inset_1px_0_0_var(--edge)] px-3 py-2 text-[length:calc(13px*var(--s))] break-all whitespace-pre-wrap">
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

export async function setComputerUsers(qc: QueryClient, id: string, users: string[]) {
  const key = ["apps"];
  const before = qc.getQueryData<Apps>(key)?.apps.find((a) => a.id === id);
  try {
    await api.setComputerUsers(id, users);
    // Keep the acknowledged list if the refresh fails, without overwriting a newer app snapshot.
    qc.setQueryData<Apps>(key, (data) => {
      if (!before?.computer || !data?.apps.includes(before)) return data;
      const updated = { ...before, users, computer: { ...before.computer, users } };
      return { ...data, apps: data.apps.map((app) => app === before ? updated : app) };
    });
    await qc.invalidateQueries({ queryKey: key });
  } catch (e) {
    toast(t("err.action"), { error: true, description: errText(e) });
  }
}

export function ComputerUsers({ a, m, logins, may }: { a: App; m: Computer; logins: Login[]; may: boolean }) {
  const qc = useQueryClient();
  const lang = useLang();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const users = a.users ?? [];
  const candidates = logins.filter((l) => ofWeb(l) && l.id !== a.owner?.id);
  const names = candidates.filter((l) => users.includes(l.id)).map((l) => l.name);
  let summary = t("share.ownerOnly");
  if (users.length) {
    if (users.length <= 2 && names.length === users.length) summary = new Intl.ListFormat(lang).format(names);
    else if (names.length) summary = t("share.firstOf", { name: names[0], n: users.length });
    else summary = t("share.members", { n: users.length });
  }
  const toggle = async (id: string) => {
    if (busy) return;
    setBusy(true);
    try {
      // PUT replaces the whole list, including grants outside a guest owner's visible logins.
      await setComputerUsers(qc, a.id, users.includes(id) ? users.filter((x) => x !== id) : [...users, id]);
    } finally {
      setBusy(false);
    }
  };
  const allFolders = !m.roots?.length;
  return (
    <>
      <Field label={t("share.with")} open={open} onClick={may ? () => setOpen((v) => !v) : undefined}>
        <span className={users.length ? "min-w-0 truncate" : "min-w-0 truncate text-ink-3"}>{summary}</span>
      </Field>
      {may && (
        <Unfold open={open}>
          <p className={`px-2 py-1.5 text-sm ${allFolders ? "font-medium text-need" : "text-ink-3"}`}>
            {t("share.access", {
              folders: t(allFolders ? (m.grant ? "share.allFolders" : "share.unknownFolders") : "share.folders"),
              shell: t(m.shell ? "share.shellOn" : "share.shellOff"),
            })}
          </p>
          {candidates.map((l) => {
            const checked = users.includes(l.id);
            return (
              <ItemRow key={l.id} id={`computer-user:${a.id}:${l.id}`}
                face={<Avatar src={l.avatar} name={l.name} size={36} />}
                name={<span className="truncate">{l.name}</span>}
                end={checked && <Check size={16} className="mr-1 text-ink-2" aria-hidden />}
                faded={busy}
                onClick={busy ? undefined : () => void toggle(l.id)}
                extra={{ role: "checkbox", "aria-label": l.name, "aria-checked": checked, "aria-disabled": busy }}
              />
            );
          })}
          {!candidates.length && <p className="px-2 py-1.5 text-sm text-ink-3">{t("share.empty")}</p>}
        </Unfold>
      )}
    </>
  );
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

/** Removes app, ir_web's login or invite id; false if it failed. */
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

/** A login's passkeys and the links waiting for a new device; add: a link for one more. */
export function usePasskeys(login: Login) {
  const qc = useQueryClient();
  const q = useQuery(passkeysQ(login.id));
  const changed = () => {
    void qc.invalidateQueries({ queryKey: ["passkeys", login.id] });
    void qc.invalidateQueries({ queryKey: ["apps"] });
  };
  // Bound on this device (passkeybind.ts): the login's own page alone.
  const add = async () => {
    try {
      await (await import("./passkeybind")).bindPasskeyHere(login.id);
      toast(t("passkey.bound"));
      changed();
    } catch (e) {
      toast(t("passkey.add"), { error: true, description: errText(e) });
    }
  };
  return { q, changed, add };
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
