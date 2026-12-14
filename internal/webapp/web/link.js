const form = document.querySelector("form");
const statusLine = document.querySelector("#status");
const code = new URL(location.href).searchParams.get("code");
const endpoint = "/v1/internal/link/confirm";
const backWrap = document.querySelector("#back-wrap");
const shareBack = document.querySelector("#share-back");
const backScope = document.querySelector("#back-scope");
const groups = document.querySelector("#groups");
const agents = document.querySelector("#agents");
const all = form.elements.namedItem("all");
const send = form.querySelector("button");
const AGENT_NAMES = { claude: "Claude", codex: "Codex", agy: "Antigravity", pi: "Pi", dsh: "DSH" };
function agentLabel(id) {
  return AGENT_NAMES[id] || id;
}
function option(parent, name, value, text, checked) {
  const label = document.createElement("label");
  const checkbox = document.createElement("input");
  const span = document.createElement("span");
  checkbox.type = "checkbox";
  checkbox.name = name;
  checkbox.value = String(value);
  checkbox.checked = checked;
  span.textContent = text;
  label.append(checkbox, span);
  parent.append(label);
}
async function load() {
  if (!code) throw new Error("缺少确认码");
  const res = await fetch(endpoint + "?code=" + encodeURIComponent(code), { cache: "no-store" });
  if (!res.ok) throw new Error(res.status === 403 ? "请先登录" : "确认地址无效或已过期");
  const request = await res.json();
  document.querySelector("#by").textContent = request.name + " · " + (request.by.name || request.by.id);
  document.querySelector("#account").textContent = "登录 · " + request.login;
  const canShareBack = !!request.admin && (!!request.back || (request.groups?.length || 0) > 0 || (request.agents?.length || 0) > 0);
  if (canShareBack) {
    backWrap.hidden = false;
    shareBack.checked = !!request.back;
    all.checked = !!request.back?.all;
    const syncScope = () => {
      backScope.hidden = !shareBack.checked;
      groups.hidden = all.checked || !request.groups?.length;
    };
    shareBack.onchange = syncScope;
    all.onchange = syncScope;
    syncScope();
    agents.hidden = !request.agents?.length;
    for (const group of request.groups || []) option(groups, "groups", group.id, group.name, !!request.back?.groups?.includes(group.id));
    for (const agent of request.agents || []) option(agents, "agents", agent, agentLabel(agent), !!request.back?.offered?.some((x) => x.agent === agent));
  } else if (request.back) statusLine.textContent = "双向互联回程需管理员批准";
  form.hidden = false;
  form.onsubmit = async (event) => {
    event.preventDefault();
    if (send.disabled) return;
    send.disabled = true;
    const data = new FormData(form);
    const back = canShareBack && shareBack.checked ? { all: all.checked, groups: all.checked ? [] : data.getAll("groups").map(Number), offered: data.getAll("agents").map((agent) => ({ agent })) } : undefined;
    try {
      const response = await fetch(endpoint, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ code, back }) });
      if (!response.ok) throw new Error(response.status === 422 ? "确认地址已失效" : "连接失败");
      form.hidden = true;
      statusLine.textContent = request.back && !canShareBack ? "已连接，双向回程待管理员批准" : "已确认";
      history.replaceState(null, "", location.pathname);
    } catch (error) {
      statusLine.textContent = error.message;
      send.disabled = false;
    }
  };
}
load().catch((error) => { statusLine.textContent = error.message; });
