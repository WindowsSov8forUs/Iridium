// The add-server page's wait (login.tsx busy): a server being logged in to, "+" one typed and not
// yet answered, "local" this computer's own starting. It never stays on with nothing to end it
// (otae, 2026-11-30: after a login it spun on, the list still saying 未授权): a list the app sends
// ends it where what it waited for is there, and a wait answered by nothing ends by its time.

/** A server as the app's list says it (login.tsx Server). */
export type Listed = { url: string; loggedIn: boolean; local?: boolean; status?: string };

/** What busy is once the app sends the list: "" where it is over (its server gone or logged in
 *  now, this computer's own running), else as it was. */
export function busyAfter(busy: string, servers: Listed[]): string {
  if (busy === "" || busy === "+") return busy;
  if (busy === "local") return servers.some((s) => s.local && s.status !== "启动中") ? "" : busy;
  const s = servers.find((x) => x.url === busy);
  return s && !s.loggedIn ? busy : "";
}

/** Where a wait is: asked (nothing answered yet: the address checked, the login begun), or the
 *  code shown (the person allowing it in the browser; the app gives up after 11 minutes). */
export type Stage = "asked" | "code";

/** How long a wait at stage may go unanswered before it ends: the app's own wait, and some. */
export const waitFor = (busy: string, stage: Stage) => (stage === "code" ? 12 * 60_000 : busy === "local" ? 90_000 : 30_000);

/** What a wait that ran out says: written as a state. */
export const ranOut = (stage: Stage) => (stage === "code" ? "已过期" : "无应答");
