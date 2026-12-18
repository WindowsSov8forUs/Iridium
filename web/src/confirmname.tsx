// What the sidebar's 需要你 shows of a need (confirms.tsx draws its card): its title, the name it
// is for, its icon. Apart from the cards, so the first screen does not carry them.
import { ArrowLeftRight, Bot, FolderLock, KeyRound, ShieldQuestion, Link2, LockKeyhole, Monitor, RefreshCw, UserPlus } from "lucide-react";
import type { Need } from "./api/types.gen";
import { t } from "./i18n";
import { IrMark, TerminalIcon } from "./ui";

/** A pairing need: an app asking to join. */
export const isPair = (c: Need) => c.kind === "app_join";

export const confirmTitle = (c: Need) => {
  const name = c.name ?? "";
  switch (c.kind) {
    case "link_confirm":
    case "app_join":
      return t("confirm.pair", { name });
    case "login_join":
      return t("confirm.login", { name: `${c.app?.name ?? ""}/${name}` });
    case "invite":
      return t("confirm.invite");
    case "secret_set":
      return t("secrets.setTitle");
    case "secret_use":
      return t("secrets.useTitle");
    case "computer_grant":
      return t(c.shell ? "grant.shellTitle" : "grant.pathTitle", { name });
    case "app_make":
      return t("need.appMake", { name });
    case "app_token":
      return t("need.appToken", { name });
    case "computer_join":
      return t("need.computerJoin");
    case "computer_leave":
      return t("need.computerLeave");
    case "link_bind":
      return t("bind.ask");
    case "ask":
      return t(c.card?.kind === "plan" ? "need.ask.plan" : c.card?.kind === "question" ? "need.ask.question" : "need.ask.permission");
  }
  return c.kind;
};

/** What a need names: the invite's or secret's name, the secrets a use wants, a pairing's code. */
export const confirmName = (c: Need) => (c.kind === "link_bind" ? t("bind.who", { node: c.bind?.node ?? "", name: c.bind?.name ?? "" }) : c.kind === "computer_grant" ? c.path : c.kind === "secret_use" || c.kind === "app_make" || c.kind === "app_token" ? (c.secrets ?? []).join(", ") : isPair(c) ? c.code : c.kind === "login_join" ? undefined : c.kind === "computer_join" || c.kind === "computer_leave" ? hostOf(c.name ?? "") : c.name);

/** An address's host. */
const hostOf = (address: string) => address.replace(/^[a-z]+:\/\//, "");

/** A need's icon, as the sidebar and its card draw it. */
export function ConfirmIcon({ c, size, className }: { c: Need; size: number; className?: string }) {
  // Another Iridium asking to link: Iridium's own mark, not a Bot's (kumo, 2026-12-05).
  if (c.kind === "link_confirm" || (c.kind === "app_join" && c.pair?.type === "iridium")) return <IrMark size={size} className={className} />;
  const I = c.kind === "ask"
    ? ShieldQuestion
    : c.kind === "link_bind"
    ? ArrowLeftRight
    : c.kind === "app_make"
    ? Bot
    : c.kind === "app_token"
    ? RefreshCw
    : c.kind === "computer_join" || c.kind === "computer_leave"
    ? Monitor
    : c.kind === "computer_grant"
    ? c.shell
      ? TerminalIcon
      : FolderLock
    : isPair(c)
    ? c.pair?.os
      ? Monitor
      : Bot
    : c.kind === "login_join"
        ? UserPlus
        : c.kind === "invite"
          ? Link2
          : c.kind === "secret_set"
            ? LockKeyhole
            : c.kind === "secret_use"
              ? TerminalIcon
              : KeyRound;
  return <I size={size} className={className} />;
}
