import { FWD_MIME, FWD_TYPE } from "./chat/fwdlink";
import { textPaste } from "./editmenu";
import { FieldMenu } from "./fieldmenu";
import { t, useLang } from "./i18n";
import { inApp } from "./irapp";
import { toast } from "./toast";

export function PageMenu() {
  useLang();
  return (
    <FieldMenu
      enabled={inApp}
      labels={{ cut: t("edit.cut"), copy: t("msg.copy"), paste: t("edit.paste"), selectAll: t("edit.selectAll") }}
      reload={t("top.reload")}
      readClipboard={serverPaste}
      onError={() => toast(t("err.action"), { error: true })}
    />
  );
}

/** Preserve the formats the chat already accepts from a keyboard paste. */
async function serverPaste(target: HTMLElement): Promise<DataTransfer> {
  if (target.matches("textarea[data-draft]") && navigator.clipboard?.read) {
    const items = await navigator.clipboard.read().catch(() => undefined);
    if (items) {
      const data = new DataTransfer();
      for (const item of items) {
        for (const type of item.types) {
          if (type === "text/plain" || type === "text/html" || type === FWD_MIME) {
            const blob = await item.getType(type);
            data.setData(type === FWD_MIME ? FWD_TYPE : type, await blob.text());
          } else if (type.startsWith("image/")) {
            const blob = await item.getType(type);
            data.items.add(blob instanceof File ? blob : new File([blob], "image." + type.slice(6), { type }));
          }
        }
      }
      return data;
    }
  }
  return textPaste(false);
}
