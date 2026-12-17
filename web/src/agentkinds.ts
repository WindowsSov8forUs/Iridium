// The agent kinds a channel can use here and on linked Iridiums.
import type { Agent, AgentInfo, App, Apps, Login } from "./api/types.gen";
import { isSeat } from "./chat/channel/setup";
import { AGENTS } from "./ui";

/** A login another Iridium shares named as a kind of agent is that kind offered (its mark, its
 *  name); any other is a role of it. */
export const farKind = (l: Login) => (AGENTS.includes(l.id as Agent) ? (l.id as Agent) : undefined);

/** What app (another Iridium) shares here that may be added: approved, no seat of the old way. */
export const farShared = (app: App, logins: Login[]) => logins.filter((l) => l.app === app.id && (app.shares ?? []).includes(l.id) && (l.approvedAt || 0) > 0 && !isSeat(l.id));

/** The shared logins that offer agent kinds, in the order the invite panel shows them. */
export const sharedKinds = (app: App, logins: Login[]) =>
  farShared(app, logins).filter((l): l is Login & { id: Agent } => !!farKind(l));

/** Pass the channel's apps only when the caller can use linked agents. */
export function availableAgents(info: AgentInfo[] | null | undefined, apps?: Apps | null) {
  const kinds = AGENTS.filter((k) => info?.some((a) => a.agent === k && !a.missing));
  const farNodes = (apps?.apps ?? [])
    .filter((a) => a.type === "iridium" && a.online && a.far)
    .map((app) => ({ app, kinds: sharedKinds(app, apps?.logins ?? []).map((l) => l.id) }));
  return { kinds, farNodes };
}
