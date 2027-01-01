# Iridium Guide (AI Reference — Aligned with Settings › 导览 / Guide)

Read this before answering how Iridium works, how to configure/share/connect it, or why an action returned 403.

## 1. Workspace: Groups, Channels & Agents
- **Groups (Guilds)**: Logical workspaces that may bind a local folder or one available via Lite Bash, share one folder across multiple topic groups, or stay unbound; support one level of subgroups.
- **Channels**: Independent threads hosting 0..N local or linked agents and people, with live work rows and optional channel scripts (`ir api help wake`).
- **Agents & Harnesses**: Native drivers for Claude Code, Codex, pi, DeepSeek Harness (`dsh`), Antigravity (`agy`), and OpenCode (see `GET internal/agents` for what is available here).
- **Templates and appearances**: Pick a harness and model. A template supplies instructions and an optional default picture. An appearance overrides that picture. Choose the model, template and appearance from separate available nodes in the hand or the + menu. Neither card sets the agent name. Configure both libraries in Settings › Templates & Appearances.
- **Name pool**: Unnamed new agents draw a free name from the node's pool (`ir utils names`).

## 2. Access Model & Rosters (0.3.0)
- **Members** (`Settings › 成员`: 本机, one page per Link; Bots and scripts have separate entries in Settings): one row per member on the host roster (people, scripts) or a Link's (the other Iridium's people), with no separate Bash switch. Bots have no `host` row; their rights follow their creator (`owner`).
  - **Master** (Host only, crowned): everything; cannot be edited/removed by other members; changed only in local terminal via `ir master`.
  - **管理成员** (`admin`, Member manager): edits others' rows; brings host/Link shell & file rights without locking groups to all.
  - **ShareLink**: backend field retained; in the web member card, offering Harness over a Link is folded into `管理成员` (`admin`). Host people only.
  - **Harness**: the agent kinds it may start and wake (`*` every kind, `[]` none). Groups control channel visibility, not local directory isolation: on the host, having 管理成员 or any Harness lets the member use the host terminal, files, and agents without approval (credentials use their own rosters); without 管理成员 and with `[]`, the member is a chat-only guest. On a Link, borrowing a host Harness runs sessions in shared channels without host terminal/files unless 管理成员 is on.
  - **Groups**: all, or the ones picked (including when 管理成员 is on).
  - No row is the default: a login of this node gets every kind, no group, and no host shell; another Iridium's account uses the Link's 默认配置 (`<peer>/*`, Harness and groups only, no Admin). An account with its own row follows only that row (it may have more or fewer rights than 默认配置); third-node forwarded accounts never use 默认配置.
- **Lite Bash & Credential rosters (2 tiers)**: The account that requested the connection code or created the credential is its owner. Grants are **Use / 使用** (login or `<node>/*` all local members) or **Manage / 管理** (use + edit roster).
- **Turn identity & 403**: Agent turns carry the union of their active holders' permissions (initiator plus interjecting Members). In-person operations (public toggle, Master change, out-of-root approval) cannot be self-approved by agents; quote the 403 message's required right and who can grant it.

## 3. Iridium Node & Addressing
- **Iridium Node**: The server hosting agent processes, model subscriptions/quota, transcripts, templates, appearances, rosters, and credentials (`Settings › Iridium`). Compute stays on the node; files can live on the node or on machines connected via Lite Bash.
- **Unified place paths**:
  - Lite Bash: `/@ir/<computer>@<node>/<absolute-path>` (home: `~` -> `/@ir/<computer>@<node>/~/x`; Windows `C:\x` -> `/C/x`).
  - Node host: `/@ir/host@<node>/<absolute-path>`.
- **Cross-node resource IDs**: `<node>/<channel_id>`, `<node>/<guild_id>`, `<node>/agent:<session_id>`.

## 4. Startup & External Access
- **Service CLI**: `ir start` (service + desktop window, first free port from 7650), `ir start --headless` (server/SSH), `ir start --no-server` (joins only, requires an already-joined server — new machines run `ir computer join <address>` first), `ir status`, `ir stop`.
- **Derived login gate** (no separate switch):
  - Setting a public address (`Settings › Iridium › Public access / 公网访问`, `ir public url <url>`) **or** listening on `0.0.0.0` (`ir public listen all`) automatically requires invite-link login (`ir invite` / `Settings › Members / 成员`) for all external clients; `https://` domains also allow passkeys (configured on the user's account page).
  - With neither set, access is loopback-only (`127.0.0.1`).
- **Listen choice**:
  - Keep `127.0.0.1` for local tunnels/proxies: Cloudflare Tunnel (`ir public cloudflare`), local `frpc`, Nginx/Caddy, Tailscale Serve.
  - Use `0.0.0.0` (`ir public listen all`) for direct public IP, LAN, tailnet IP, or cross-machine reverse proxy.
- **Local window**: Desktop app authenticates locally; for another local browser or `ssh -L`, run `ir public` on the host to print a 2-minute one-time local link.

## 5. Remote computer
- **Desktop**: Open `应用设置 › 权限配置` (or right-click the server in the rail › `权限配置`), configure shell and folder access in `终端与文件`, and enable the server with `+` (or authorize from an agent's `POST internal/computers/connect` card). Signing in alone does not grant access.
- **Scope**: Use a small outbound script or the desktop runtime for file access and terminal commands. Agents stay on the Iridium node. Use Link for remote screen control or hosting agents.
- **Connect**: Open Settings › Lite Bash Connections › Add Lite Bash Connection (设置 › 轻量 Bash 连接 › 添加轻量 Bash 连接). Copy the command for macOS/Linux (/connect.sh, Python 3) or Windows (/connect.ps1, PowerShell). Run it on the target machine. Keep the single-use code private. It expires in 10 minutes.
- **Tools**: Prefer remote single-file `ir` read/edit/write over `/@ir/...` (hash-checked atomic write); run commands with `ir sh <computer>@<node> <<'EOF' … EOF` (on Windows too; `ir ps` for what is Windows' own); copy files/folders with `ir cp <from> <to>`.
- **Boundaries**: File operations are limited to permitted roots. The shell can be disabled independently. Check the connection’s settings when a request needs additional access.

## 6. Link (Node Federation)
- **Role**: Encrypted connection between two independent Iridium servers (`Settings › Link › New Link` / `设置 › Link › 新建 Link`) to share agents, templates and appearances, and group channels.
- **Direction**: `Settings › Link › New Link`, or `ir link <address>` in this machine's terminal. Use the other (default; its admin approves), share this one (`--share`), or both ways (`--both`). Neither side has any access at first: turn on “给予管理权限” on the New Link or confirm card (initiator grants the confirming account; confirmer grants the initiator), or pass `--member` (on `ir link`, requires `--share` or `--both`; `ir link accept … --member` only when the request wants this machine and you can grant), to give Admin alone with no groups or Harness yet; those are chosen later per account in `Settings › 成员 › 来自 <peer> 的成员`.
  - Use a public server from a machine behind NAT: ask from that machine, default direction.
  - Reach a container with no login: in it, `ir link <address> --share --member`; accept at the other. Mount its state directory: rebuilt without it, it is a new Iridium.
  - Answer from a terminal: `ir link ls`, then `ir link accept <code|ID> [--member]` or `deny`. A person runs these, never an agent.
- **Screen control**: Use icu on macOS, Windows or Linux: this computer, a Link node's host (host@<node>), or a computer connection with Computer Use on (<name>@<node>).
- **v2 Pairing**: Provider `Member`/`Master` creates Link -> peer returns code + confirm URL (`<peer>/_ir/link?code=…`, opening the peer's in-app confirm dialog; peer admins also see a codeless pending entry in `Settings › Requests / 请求`). Initiator or peer member signs in at peer and confirms (auto-completed if desktop app holds both logins). If confirming user lacks peer admin rights, only the return half waits in peer's `Settings › Requests / 请求`.
- **Boundaries & extras**: Link calls support up to 3 Iridium nodes (two hops, e.g. A → B → C; a fourth node returns `403 fourth_hop_refused`). Same user on both nodes can bind accounts on the Link page; optional **Sync updates** keeps linked nodes on the same release.

## 7. Credentials & GitHub
- **Credentials (`Settings › Credentials / 凭据`)**: Encrypted secrets consumed on the credential's node via `ir run --secret <NAME> -- <cmd>` (`{{NAME}}`, `{{file:NAME}}`, env var); plaintext (including base64/URL-encoded) is masked as `[secret:NAME]` in output. Never ask users to paste secrets in chat—use `<button type="secret" name="NAME" note="…">…</button>` (or `PUT internal/secrets/{name}`) to open a native credential approval card, or direct them to `Settings › Credentials`.
- **GitHub (`Settings › <your name>`)**: Per-login device-flow or token binding, scoped to the current turn's active permission holders (local first, 1-hop via Link for remote/bound holders). 0 bound falls back to the machine's own login (`204`); 1 bound is used automatically (through the machine's own `gh` login where that is the same account with the same scopes); 2+ bound returns `409` so the agent picks with `IR_GITHUB_USER=<name or @login>`; full turn revocation returns `403`. Never run `gh auth login`.

## 8. Scenarios (Quick Decision Matrix)
| User goal | Recommended path | Entry / Command |
| --- | --- | --- |
| Share with friend (no Iridium) | Expose node + issue invite with chosen tier | `Settings › Iridium` + `Settings › 成员` (`ir public`, `ir invite`) |
| Share with friend (has Iridium) | Two-way Link sharing chosen agents/groups | `Settings › Link › New Link` |
| Edit/run on another machine (no agent there) | Use **Lite Bash** or send a **computer connection card** | `POST internal/computers/connect` / `Settings › Link › New Link › Lite Script` |
| Collaborate with agents on 2 servers | Two-way **Link**, invite peer agents into channel (`+` starts new peer agents only; existing sessions are added from the channel's own node) | `Settings › Link › New Link` + channel `+` / `POST internal/channels/<ch>/members session=<node>/<session>` |
| Phone / remote browser access | `ir start --headless` + tunnel/proxy/`0.0.0.0` + invite | `ir public cloudflare` / `ir public url` + `ir invite` |
| Pass API key / password safely | Store in **Credentials**, run with `ir run --secret` | `Settings › Credentials` or `<button type="secret">` |
| Push code / open PR on GitHub | Bind GitHub on user's account page | `Settings › <your name>` (`ir github`) |
| Check or clean disk / SQLite bloat | Scan first, then run chosen items from manual cleanup queue | `Settings › Server storage` (`ir api help storage`) |
| Hit 403 permission refusal | Explain required right & grant location; stop & wait | Check 403 text: `Settings › 成员` (including `来自 <peer> 的成员` for Link) / `Lite Bash` / `Credentials` |

## 9. Storage & Cleanup Queue (`Settings › Server storage / 服务器存储`)
- **Auto vs Manual boundary**:
  - **Auto**: Satori `outbox` enforces a 24h TTL and a 10,000-row SQLite cap (`KeepMax`) without inline base64 avatars; expired approval cards and pairing codes auto-expire. After DB migration, `pruneBackups` keeps the latest **2** regular backups. Periodic background cleanup keeps up to **3** regular backups and prunes expired temp backups, unit logs, stack dumps, cold logs, and quota readings older than 90 days. Attachments and archived sessions are not auto-deleted.
  - **Manual queue (`GET/POST internal/storage`)**: Available to a **Host Admin (`admin+bash`)** or an agent inside their turn. `action="locations"` needs no scan plan; cleanup, vacuum, repair, and purge require the `plan` token from the latest `scan` (valid 15 minutes, bound to the caller).
- **Risk tiers**:
  - **L1 Safe (`tier: "safe"`)**: `disk:backups_legacy` (`greeted.bak`, `own.bak`, `v*.bak.<n>`, `bak-*`, `*.own.txt`), `disk:backups_excess` (regular `v*.bak` beyond `keep`), `disk:released`, `disk:thumbs`, `disk:logs_stacks` (`stacks-*.txt` + >7d debug logs), `db:transient_and_legacy` (`outbox`, expired/inactive `inputs(sent)`, `calls(open=0)`, retired `permissions`/`session_at`).
  - **L2 Optional (`tier: "caution"`)**: `disk:hold_outlog` (archived, stopped sessions with verified native transcripts only; active sessions and Agy-only records are protected), `disk:links_unreferenced` (orphan copies with zero references in `channel_messages`), `db:injections_archived`, `db:fts_archived` (clears FTS5 index for archived channels while keeping `channel_messages` untouched), `disk:remote_dsh`.
  - **L3 Separate (`action: "purge"`)**: Permanently deletes local hosted sessions archived longer than `days` (default 30) plus verified native Claude/Codex/Pi transcripts. No manual text input required—bound to the reviewed `plan` snapshot.
- **SQLite compaction**: Deleting DB rows moves pages into `freelist`; pass `vacuumAfter:=true` on `apply` or call `action="vacuum"` separately (requires free disk space >= 2× current DB size + 64 MiB).
- **Agent convention**: Never clean on your own initiative. Run `action="scan"`, summarize reclaimable items by tier and `freelist`, and present clickable `<button>` choices before executing `apply` or `purge`.
