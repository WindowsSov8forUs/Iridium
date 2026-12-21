# 网页（ir_web，`internal/webapp`）

网页是内置的应用，单独一层，站在核心（`docs/gate.md`）前面，同一个进程。浏览器才需要的都在这里：Passkey、Cookie、邀请、首次设置链接、公网地址和它的 Host/Origin 检查、private 缓存、网页文件本身。

## 开和关

- 开：设了公网地址（`ir public`）。关：没设（`ir public off`），只能在主机的 CLI 上（决定 3）。不另设开关。
- 关着时：TCP 上不出登录页（`/_ir/login`、`/_ir/join` 跳回 `/`），不收 `/_ir/api/*` 的 Passkey 请求，不认 Cookie；本机浏览器是主机的页面，查过 Host（只认回环名字和 `hosts`）和 Origin 后经 `gate.AsHost` 交给核心。带 TOKEN 的照样进。
- 开着时：浏览器要 Cookie；回环上带转发头的也一样（cloudflared 从回环连进来）。本机自己的窗口（回环 Host、回环来源、没有转发头）照旧是主机，见 `docs/gate.md`“本机的窗口”。Host 只认公网地址的主机名；带 Bearer TOKEN 的另认回环名字。

## 一个请求怎么走

| 请求 | 去向 |
|---|---|
| `/_ir/*`（头像除外） | 网页层自己答：页面、`/_ir/health`、`/_ir/api/session`、Passkey 流程、登出 |
| 带 `Authorization: Bearer` | 原样交给核心（应用、执行端 `/v1/internal/exec`、远端 `ir` `/v1/internal/cli`、配对、`/v1/events`），公网模式下响应改 private |
| 网页关着 | 查 Host/Origin 后经 `gate.AsHost` 算本机：带本机登录的 cookie（`ir_local_login`）是那个人，没有是谁也不是（`docs/node.md`“本机”） |
| Cookie 有效 | 去掉 Cookie，设 `Authorization: Bearer <ir_web 的 TOKEN>`、`Satori-Platform: ir_web`、`Satori-User-ID: <登录 ID>`（浏览器自己带的这几个头一律替换），交给核心 |
| 都没有，路径是开放的 | 不带身份交给核心（配对、`/v1/events`）或网页文件（图标、manifest） |
| 其余 | 页面导航 302 到 `/_ir/login?next=…`，别的 401 |

`/v1/internal`、`/v1`、`/_ir/avatar/` 交给核心，别的路径是网页文件（只给主机的页面和登录了的浏览器）。

转发的请求网页层自己记着：登出、会话过期、登录被删时取消它们的 context，事件流和 WebSocket 跟着断；换公网地址时旧的那层全部取消。

## 设备登录（kumo，2026-12-02）

网页上（设置 › 你、成员的页）这一列叫“登入”（英文 Sign-ins，kumo，2026-12-08），数量写“N 个”。

叫法：**签发**（发一次性链接，谁打开就登录那台设备：新登录由非访客或主机发；已有的登录由非访客、主机或它自己发）、**设备登录**（一台设备的登录）、**添加设备**（已登录的设备批准一台新的）、**删除设备**（撤销一台设备的登录；界面上是垃圾桶，以前叫锁定，kumo，2026-12-02）、**通行密钥**（Passkey）、**身份验证器**（TOTP 应用）、**续期**（30 天到了，在同一台设备上用通行密钥或身份验证器恢复，不用重新签发）。

- 每个设备登录是 `web_sessions` 的一行，有自己的 ID：怎么来的（`via`：签发、添加设备、通行密钥、续期；之前的是空）、浏览器（`Mac · Chrome`；桌面应用是电脑名）、大概的位置（经 Cloudflare 来时的 `CF-IPCountry`，只在对端是回环时信）、建于、最近使用、到期。登录本人和非访客在身份页看得到，可锁定。
- 180 天，从建的时候算，用不用都一样；签发、添加设备、通行密钥、续期都一样（kumo，2026-12-02：先定 30 天，改回 180，设置里可锁定）。到期后那一行再留 90 天（标“已过期”），只为续期。
- **设备的钥匙**（内置验证器）：登录时页面用 WebCrypto 生成 ECDSA P-256 密钥对，私钥不可导出，存在 IndexedDB（库 `ir-key`，表 `key`，记录 `self`：`{id, key}`；`gate.js` 和网页 `devicekey.ts` 共用。2026-12-03 到 12-08 在 `ir-device`，和本机缓存同库，谁先建库谁的表才在：跑过网页的浏览器和应用存不下钥匙，登录全成了未绑定。那里留下的钥匙照旧读出并搬到 `ir-key`；本机缓存的库升到版本 2，补建自己的表），公钥随登录交给服务器，记在那一行（`pub_key`）。桌面应用窗口内检测到预加载桥接 `window._irAppCall` 时，不访问 `crypto.subtle` 与 IndexedDB，改为通过原生桥接把私钥按来源存在应用配置目录的 `device-keys.json`（`0600`，见 `docs/app.md`“登录”）。 网络暂时中断或服务器繁忙时，页面保留当前登录并退避重试，恢复联网时立即重试（WindowsSov8 #1134）。
- **Cookie 很短**：`__Host-ir` 只活 10 分钟（`CookieTTL`，一个常数），HttpOnly、Secure、SameSite=Strict（桌面应用的 Lax，见 `docs/app.md`），库里只存当前那个的哈希。下一个靠证明：`POST /_ir/api/device/challenge {device}` 拿一次性 nonce（1 分钟），用私钥签 `iridium-device-proof\n<公网地址>\n<设备 ID>\n<nonce>`，`POST /_ir/api/device/renew {device, nonce, signature}`，验过发下一个 Cookie。上一个在它自己到期前还能用（别的标签页还没拿到新的）。网页在一半时提前换，回到前台时、请求遇到 401 时也换一次再重试，看不到登录页；导航遇到过期 Cookie 先到登录页，登录页先用钥匙换，成功就回原处（`#` 后的位置也保留）。
- **流也跟着 Cookie**：转发的请求（事件流、WebSocket）带着打开它的那个 Cookie 的到期时间，到了就断（每 30 秒查一次），页面用新 Cookie 马上重连。所以从浏览器里拷走的 Cookie 最多用 10 分钟，续不了，开着的流也留不住。
- **没有钥匙的浏览器**（没有 WebCrypto 或 IndexedDB，隐私窗口丢掉 IndexedDB）：照样登录，但 Cookie 是会话 Cookie（关浏览器就没；桌面应用的带 `Max-Age` 到那一行的期限，应用重启不丢），那一行最多 12 小时（`UnboundTTL`），列表里标“未绑定”。不会悄悄退回 30 天的裸 Cookie。
- **之前的登录**（没有钥匙、没有 `via`）：旧的长 Cookie 照旧有效到它原来的期限；网页下次打开时生成钥匙，`POST /_ir/api/device/bind {key}`（带旧 Cookie），从此换成短 Cookie，30 天从那时算，旧 Cookie 作废。所以升级不会让谁掉线。未绑定的新登录不能这样补绑。
- **锁定**：那一行删掉，Cookie 立刻无效，它转发着的请求立刻取消（流、WebSocket 当场断），钥匙再也换不到 Cookie。登出也是锁定自己这台。
- **续期**：180 天到了，同一台设备的登录页用钥匙证明是这台（`renew` 回 `expired`），登录有身份验证器时出代码框，`renew` 带上 6 位代码就恢复：同一行，180 天重新算，`via` 记为续期。身份验证器单独登录不了陌生设备：没有那台设备的钥匙就没有续期。连错 10 次锁这台设备的续期 1 小时，非访客或主机可提前解锁；有通行密钥的照旧用通行密钥登录。都没有就重新签发。
- 能防的：拷走的 Cookie、抓包拿到的 Cookie。防不了的：在这个浏览器配置里跑的代码（恶意扩展、XSS 能直接用钥匙签名）；整个浏览器配置被拷走时，Chromium 系在多数平台上把不可导出的私钥序列化存在配置目录里，拷走就能用（Apple 平台的浏览器 WebKit 用钥匙串里的密钥包一层；桌面应用改为本地 `0600` 文件 `device-keys.json` 保存，不经 WebKit 钥匙串）。

## 签发（邀请）

- 新登录只能靠签发：`https://<域名>/_ir/join#<token>`，10 分钟，一次，只登录打开它的那一台设备；`#` 后面不进服务器日志。打开后起名（名字上面一行“登录保存在这个浏览器”：登录跟着这个浏览器里的钥匙；桌面应用自己的窗口不写，kumo，2026-12-08），按“进入”就登录（不再要通行密钥），同时在核心里建登录并批准（`CreateWebLogin`），再调 `OnJoin`（邀请带的身份、频道给新登录）。
- 首次登录引导（WindowsSov8 #625、#673，`web/src/welcome.tsx`）由服务端 `me.welcome` 驱动。支持绑定通行密钥时先提示设置，可跳过。管理员有 Bash 权限，且本机和在线 Link 节点都没有可用 Agent 时，再显示两个入口，分别打开 Harness 安装页和 Link 设置，也可选「先进入 Iridium」。没有适用步骤时静默完成。GitHub 绑定移出引导，保留在设置里。桌面端下载入口移到网页端左下角头像面板（`settings.tsx`，GitHub Releases + 本系统直链）与「设置 › 应用设置」；桌面浏览器不再提供 PWA「安装为应用」（仅移动端保留添加到主屏幕）。
- 登录页两个键下面一行“邀请链接”，同应用“添加服务器”的输入框：粘贴或回车就打开那个链接的 join 页（别的 Iridium 的也行；只给一串 token 时算这台的）。首次登录（`setup`）时在邀请链接框上方展示终端代码块（`ir invite`，带复制键）引导签发链接。
- 签发给已有的登录（设备丢了、到期又没绑定）：同一个路由 `POST /v1/internal/invites {login}`，链接打开不起名，写“以 <名字> 登录”和同一行“登录保存在这个浏览器”。不在邀请列表里，在那个登录的设备列表里（“等待签发的设备”），登录删掉时一起作废。
- 给自己签发（kumo，2026-12-07）：每个登录（访客也行）在自己身份页的设备一块点「签发链接」，链接只显示一次，带复制键，10 分钟。给别的登录签发照旧只有非访客和主机。由添加设备、命令行进来的设备不能给自己签发（403 `added_device`，同它不能批准添加设备：一台被别人放进来的设备不再放别的进来）；一个登录自己签发的、没用的链接最多 5 个（429 `too_many_links`，撤掉一个就能再发）。agent 一律 403。打开链接照旧走“防护”的限速。
- 每个登录都能自己绑定通行密钥和身份验证器，没有“允许自行绑定”（kumo，2026-12-02）。
- 邀请占着的名字别的登录不能用；邀请可按 ID 或名字撤掉（`DELETE /v1/internal/apps/{id}`）。
- 首次：开着且还没有登录时，启动会在状态目录写 `setup-token`（0600，不过期的 join 链接）；每次重启换新的，有了登录就删掉。
- 最后一个有通行密钥的登录删不了（`MayRemove`，409 `last_passkey`）。

## 添加设备

- 不用二维码（kumo，2026-12-02：电脑浏览器扫不了；签发链接、邀请的二维码也一起删了，只有苹果相机能开、也没人用）。新设备的登录页先是两个选项：「用通行密钥登录」（有通行密钥时）和「用已登录的设备添加」。点了后者显示一个短代码（`POST /_ir/api/app/start {device: true, verifier}`，进登录页时就先要好，点了直接出来），下面「返回」回到两个选项；两种状态占同一块地方，上面的头像不动。代码下面写着要去的地址：已登录的设备打开 `/_ir/app`（身份页不再有「添加设备」，kumo，2026-12-07：新设备用签发的链接或通行密钥进），输入这个代码（`POST /_ir/api/app/code {code}` → `{id}`，大小写、空格、横线都不论；没有这个代码算一次失败，进限速），再看到新设备的浏览器、大概位置和三个两位数，按新设备上显示的那个即允许（数字匹配，见下）；新设备轮询拿到一次性凭证，带上自己的钥匙 `POST /_ir/api/app/finish {ticket, key}` 登录。一次允许只进一台，10 分钟。同一个标签页来回切换、刷新都接着用同一个请求（`sessionStorage`），到期、被拒或用掉才要新的；同一来源最多挂 5 个，再要时顶掉最旧的，不拒、不算失败（kumo，2026-12-02：来回切几次就“尝试太多次”）。挂着的请求代码互不相同。
- 数字匹配（kumo，2026-12-08，同身份验证器的登录提示）：每个请求在 `app/start` 时由服务器定一个 10–99 的数（回给新设备 `number`）和另外两个互不相同的数，三个打乱后给批准页（`app/info` 的 `choices`，不给哪个是对的，也不给代码）。批准页：左上是请求方（头像，桌面应用带 Ir 小标、`ir` 带 >_；名字，下面一行“请求登录 · 地区”），中间三个数各是一张白卡（`g-picked` 那套），下面“拒绝”是淡色字。按对的数 `app/answer {id, allow: true, pick}` 即允许（桌面应用的请求、批准的浏览器和应用在同一网络时例外：不给 `choices`，页面是“拒绝”“允许”一对，`allow: true` 不带 `pick` 即允许，见 `docs/app.md`“登录”）；按错的，服务器拒掉这个请求（403 `wrong_number`，页面写“数字不对，已拒绝”），新设备要重新发起；`allow: true` 不带 `pick`（旧页面）也算错。浏览器的添加设备：新设备先显示代码，已登录的设备输入代码后（`app/poll` 回 `seen: true`）换成这个数和“在已登录的设备上选择这个数字”。
- 由添加设备进来的设备不能再批准别的设备（403 `added_device`）；签发、通行密钥、续期来的可以。
- 桌面应用的登录是同一套（`internal/webapp/applogin.go`，`docs/app.md`“登录”），以前的“加设备链接”并进了这里和签发。签发的链接贴进应用，应用自己的窗口打开它，不经浏览器（`join/enter` 带 `app: {id, secret}`，见 `docs/app.md`）。
- 一个客户端同时最多 5 个待批，全部最多 200 个。

## 命令行（kumo，2026-12-04）

终端里的 `ir`（聊天，`ir cli`）连别的 Iridium 用自己的设备登录，取代“电脑的 TOKEN 以主人身份说话”。

- `ir login <地址>`：和添加设备同一套（`app/start` 带 `cli: true` 和电脑名），终端打印要打开的地址和要选的数，在已登录的设备上选中它即允许（数字匹配，见“添加设备”）；批准页左上写电脑名、“请求登录”，头像带 >_ 小标。只能人在终端里跑，agent 的 `ir` 不行。
- 登录是这台终端自己的设备：`via` 是 `cli`（设备列表里写“命令行”，平台是“电脑名 · ir”），在身份页和别的设备一样能删。钥匙（ECDSA P-256）在本机生成，和设备 ID 一起存在 `<join 目录>/logins/<主机-端口>.json`（0600）；Cookie 10 分钟，用钥匙签名换下一个，和网页一样。
- 钥匙在磁盘上，那台电脑上跑的 agent 和程序也读得到，所以这种登录只放聊天用的路由（`internal/server/clichat.go` 的 `chatRoutes`：Satori 的方法和 `/v1/events`，`/v1/internal/` 里 `me`、`apps`、`agents`、`roles`、`button`、`block.*`、会话的读取和 `model`/`effort`/`mode`/`interrupt`、文件读取、频道的 `members`/`people`），别的 403 `no_permission`；不能批准别的设备，到期不能用身份验证器续期（重新 `ir login`）。没有钥匙不给登录（400 `bad_key`）。
- `ir cli`：本机 socket 有 Iridium 就用本机的；没有或 `--server <名字>` 时用登录过的那台，几台时列出来选。`ir logout <地址>` 在那边退出并删掉本机的文件。
- 这台自己（kumo，2026-12-07）：`ir login` 不写地址，或写这台的地址（公网地址、`local`、回环加监听端口），不走代码核对：经 socket 直接登录成这里的一个人（本机登录，`docs/node.md`“本机”），`--as <名字>` 指定是谁；设备列表里平台是“主机名 · ir”。`ir logout` 不写地址就是退出这台。
- `ir login link <登录>`（kumo #76）：给这个登录签发一条添加设备的一次性链接（`POST internal/invites {login}`，10 分钟），打印链接和到期时间。要公网地址，没有就直接说；只能人在本机终端里跑，agent 和这台 Iridium 自己网页里的终端都不行（服务端按 `X-Iridium-Term` 拒绝）。

## 通行密钥

- 可选。从自己的身份页绑定（`POST …/passkeys/options`，再 `POST …/passkeys {flow, response}`）：登录本人在这台设备上。已有的照旧能用，不迁移。
- rpID 是公网地址的主机名：换域名，所有通行密钥作废。每次注册用新的随机 user handle、不带 excludeCredentials；登录用可发现凭证，不把凭证 ID 发给未登录的人；计数器回退就拒绝。名字按 AAGUID 认提供方，认不出写建它的浏览器。设备类型可手设，没设按用它的浏览器。
- 删通行密钥：用它登录的设备一起退出；可以删到一个不剩。

## 身份验证器

- 从自己的身份页绑定（同上：登录本人）：`POST …/authenticator` 给新密钥（只这一次：文字、`otpauth://` 链接、二维码），`PUT …/authenticator {code}` 用一个代码确认才存。存在登录那一行，用凭据的密钥（`secrets.key`，AES-256-GCM，附加数据绑登录）加密，之后从不返回。重设就是再绑一次；移除：本人或非访客。
- RFC 6238：SHA-1、6 位、30 秒、前后各 1 步；同一步的代码只收一次（记最后收的步）。

## 防护

- 登录的路由按客户端（`gate.ClientKey`，IPv6 按 /64）数失败：10 分钟里 20 次，这个客户端 10 分钟内一律 429（签发、通行密钥、设备证明和续期、添加设备）。别的客户端不受影响。失败照旧记日志。TOKEN 不限速（kumo，2026-11-18，见 `docs/gate.md`）。
- 非安全方法和 WebSocket 升级：Origin 必须是公网地址，`Sec-Fetch-Site` 有的话必须是 `same-origin`；本机模式 Origin 的主机要等于 Host，都没带（curl）就放行。
- 自己的响应 `no-store`，页面 CSP 只许本站脚本、样式，禁 iframe。

## 存储

`Store`：`Creds`（登录那一行的 `user_handle`、`passkeys`、`totp`（密文）、`totp_at`、`totp_step`）、`invites`（`login` 非空是给已有登录签发的）、`web_sessions`（按 `id`：`hash` 当前 Cookie 的哈希、`cookie_until`、`pub_key`、`via`、`platform`、`place`、`fails`、`renew_locked_until`、`app`、`machine`（桌面应用的电脑）、`passkey`、`device`、时间）。迁移 53；`machine` 54；55 删掉 `self_bind`。登录那一行是核心的，这些跟着它走。

## 路由（都在 `/_ir/` 下）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/_ir/login`、`/_ir/join`、`/_ir/app`、`/_ir/app/finish` | 页面，网页关着时跳回 `/` |
| GET | `/_ir/gate.js`、`/_ir/gate.css` | 页面资源 |
| GET | `/_ir/health` | `{"ok":true}`，`ir public` 测通用；启动中 503 `{"ok":false,"starting":true}`（`docs/public.md`“更新不断连”） |
| GET | `/_ir/api/session` | `{authenticated, name, local, setup, passkey, device?: {id, bound, legacy, until}}` |
| GET | `/_ir/avatar/<id>` | 头像（核心答） |
| POST | `/_ir/api/join/check` | `{token, name?}` → `{name?, nameError?, add?}` |
| POST | `/_ir/api/join/enter` | `{token, name?, key?, app?: {id, secret}}` → 登录这台设备，`{device}`；带 `app` 是桌面应用的窗口（`app/start` 的请求和它的秘密），不对 403 `app_expired` |
| POST | `/_ir/api/login/options`、`/verify` | 通行密钥登录，`verify` 带 `key` |
| POST | `/_ir/api/device/challenge`、`/renew`、`/bind` | 设备的钥匙：nonce、换下一个 Cookie 或续期（带 `code`）、之前的登录补绑 |
| POST | `/_ir/api/app/start`、`/poll`、`/info`、`/answer`、`/finish` | 添加设备和桌面应用的登录 |
| POST | `/_ir/api/logout` | 锁定本设备，断开它转发的连接 |

`/_ir/` 下的 WebSocket 一律 404。
