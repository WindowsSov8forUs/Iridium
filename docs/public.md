# 公网访问

把这台电脑的 Iridium 开到公网，手机在外面也能用（otae-c，2026-11-30 定，取代 `plan.md`“Cloudflare 一键上公网”的流程）。网页、桌面应用、`ir public` 是同一套步骤的三个入口。登录照旧是 Passkey（`docs/web.md`）。

每台电脑都能各开一个：本机开着公网的同时，也能接入别处的 Iridium，不冲突。

## 方式

| 方式 | 要什么 | Iridium 做什么 |
|---|---|---|
| Cloudflare | 一个托管在 Cloudflare 上的域名 | 下载 cloudflared、浏览器授权、建隧道和 DNS、跑隧道 |
| 自己的地址 | 已经能从外网到这台电脑的 HTTPS 地址（反代、Tailscale Funnel 等） | 只做外网检查 |

- 地址必须固定：Passkey 绑在域名上，换了地址全部作废。所以不用 trycloudflare 这类临时地址。
- 不做：项目方代发子域名（要运营服务、防滥用）；单独一种 Tailscale 方式。Funnel 自己开好（`tailscale funnel 7810`），把 `…ts.net` 地址填进“自己的地址”就行。

## 步骤

步骤由 Iridium 记着，做到哪一步记到哪一步：中途离开（关页面、Ctrl+C、换个入口）再回来，从断的那一步接着做。哪一步出错就停在哪一步，重试只重做这一步。

Cloudflare：

1. **cloudflared**：没有就从 GitHub 下最新版，校验后放进状态目录。显示版本，下载中写“下载中 37%”。
2. **授权**：`cloudflared tunnel login`，在浏览器里选域名。自动打开浏览器，链接同时给出（可复制、再开；远程 ssh 时在自己电脑上开）。完成后显示域名。
3. **子域名**：默认 `ir`，确认后往下走。已有同名 DNS 记录：是本机这条隧道的，直接复用；别的记录不覆盖，只能换名字（行变红，“已有 DNS 记录”）。
4. **隧道**：建隧道 `iridium-<机器名>`、加 DNS 记录，由 Iridium 跑起来（见“隧道”），连上后写“已连接”。
5. **外网检查**（见下）。

自己的地址：先给出本机地址 `http://127.0.0.1:<端口>`（反代、Funnel 要指向它，可复制），填公网地址，然后外网检查。

### 外网检查

两种方式共用。从外网请求 `<地址>/_ir/health?probe=<随机串>`，三关都过才算通：

- **能到**，而且是 HTTPS。不通写原因：超时、不可达 502、不是 HTTPS。
- **是这台 Iridium**：回答里带着这次的随机串。否则“不是这台 Iridium”。
- **认得出是外来的**：Iridium 回答它把这个请求看成本机还是外来（Host 不是回环名，或带转发头）。看成本机的写“无法区分外网请求”，直接拒绝，不给“仍然开启”：否则这条管道转进来的请求会被桌面窗口那条“回环当本机”的规则（`docs/app.md`“公网下的窗口”）放过，绕过 Passkey。
- **转发标明来源**（otae-c，2026-12-01）：再经公网地址发两次检查，Host 写成 `127.0.0.1:<端口>` 和监听的本机地址（`listen` 是具体地址时），不带转发头。哪次到了 Iridium 还被看成本机，就是保留 Host、不加头的转发器，写“转发未标明来源”（`forwarded_unmarked`），拒绝：这样的转发器后面，所有访客对限流、日志来说也都像本机。Cloudflare（Host 不对就不转）和加 `X-Forwarded-For` 的反代都能过。这一关不代替本机 cookie。

检查期间还没有公网地址，网页层只认回环名字的 Host：检查的那几十秒里，只为这个地址放行 `/_ir/health`。

**通过之后才设 `public.origin`**（这时 Passkey 才生效）；不通就什么都不改，本机照旧不用登录。最多等 3 分钟。

## 网页

入口在管理 › Iridium 的详情里，一行“公网访问”，同“缓存”一样点了原地展开（`docs/前端设计规范.md`）。关着写“关”，开着写地址和复制键。

- 展开：方式用分段切换（Cloudflare｜自己的地址，默认 Cloudflare），下面先列出全部步骤，按“开始”才下载、弹授权；展开本身什么都不做。
- 步骤一行一项：左边状态（✓、转圈、空圈、红色叹号），名字，右边一个状态词（版本、域名、地址、已连接、出错原因）和重试键。
- 开着时展开：方式、状态（已连接、已断开）、“关闭公网访问”（按两次，第一次变红“确认关闭”）。
- 不放邀请：开通后成员组末尾的“邀请”一行就出现了（它只在有公网地址时有），邀请用它。

## 桌面应用

“本机与授权”页“此电脑”一行的地球键只是状态灯和跳转：开着为绿；点了主窗口切到本机的网页（同点“此电脑”那一行），打开管理 › Iridium 并展开“公网访问”。“在左侧栏显示此电脑”关着也照样切过去。这一页不再自己跑流程，下面授权链接、邀请、出错那几行去掉。

## 命令行

```
ir public                                  # 关着：问方式，按步骤走；开着：地址、方式、状态，和一次性本机链接
ir public cloudflare [--host ir.example.com]
ir public url https://ir.example.com
ir public off
```

- 不带参数是交互的；带了参数不问，直接走。和网页走同一套步骤、同一份状态：一边做到一半，另一边接着做。
- 终端里每一步同一行原地更新；不是终端时每步打一行。
- 出错停在那一步，退出码非 0；再跑一次接着做。
- 最后打地址和一行 `邀请  ir invite`，不在流程里生成邀请。
- 开着时，本人跑（不是 agent）还打一行“本机”：本机浏览器用的一次性链接（2 分钟、一次），见“本机窗口”。

```
$ ir public
方式
  1  Cloudflare        Cloudflare 上的域名
  2  自己的地址        反向代理、Tailscale Funnel 等
选择 [1]:
✓ cloudflared   2026.11.0
✓ 授权          example.com
子域名 [ir]:
✗ 子域名        ir.example.com 已有 DNS 记录
子域名 [ir]: ir2
✓ 子域名        ir2.example.com
✓ 隧道          已连接
✓ 外网检查
公网访问  https://ir2.example.com
邀请      ir invite
```

- 谁能跑：开、关、换方式只有信任的人本人，在终端里（照旧，agent 不能替你跑）或网页上点。看状态（开着时的 `ir public`）信任的人发起的回合里的 agent 也能；基本登录、不信任的应用和它们回合里的 agent 不能。

## 本机窗口

开了公网地址，本机的窗口照旧不用登录（otae-c，2026-11-30）：Host 是回环名或本机的这个地址、来源是同一地址、没有转发头的请求，就是本机自己。以前要 `public.localWindow` 这个开关，只有桌面应用开公网时写；用 `ir public` 开的没有它，窗口报 `bad_host`，重启后“此电脑”换成公网地址、没登录，像是不见了。现在规则一直生效，这个字段不再读。

- 桌面应用“此电脑”永远是 `http://127.0.0.1:<端口>`（`listen` 是具体地址就用那个地址）。以前换成了公网地址的，启动时换回来；列表里另有一项同一地址的，去掉（移除一项时会连同本机一起删）。
- 地址和头只是必要条件（otae-c，2026-12-01）：还要本机 cookie `ir_local`。不加转发头、保留 Host 的转发器（socat、`ssh -R`、TCP 模式的 frp、没开 `forwardfor` 的 HAProxy、`proxy_set_header Host $host` 又不加 `X-Forwarded-For` 的 nginx）后面，外网的人写 `Host: 127.0.0.1` 就和本机一样，只凭地址会被当成本机、绕过 Passkey。
- cookie 的值是状态目录里 `local-window` 文件的密钥（0600，没有就生成）。桌面应用经本机 socket 拿（`POST /v1/internal/public/local`，只给主机自己的 `ir`，agent 不行），在建页面前设好。本机的浏览器（包括 `ssh -L` 过来的）：在这台电脑上运行 `ir public`，打开它打印的“本机”链接（`/_ir/local?code=…`，2 分钟内、只能用一次；错的、用过的、过期的一律 403，不说是哪种），换到 cookie。Passkey 在回环地址上用不了（它只认公网地址），所以只有这条路。
- 开公网地址时不换密钥：它只给过本机的人（socket、socket 给的码），带不进没当过主机的人；换了反而让正在开公网的桌面窗口掉线。删掉这个文件（下次打开网页层时）就换。
- 没开公网地址（只本机模式）照旧不要 cookie：回环上的就是本机。在这种模式前面自己接转发器，外网的人就是本机，这是用户自己的事；要从外网用就开公网地址。
- 外网检查还会挡住这种转发器（见“外网检查”）。
- `listen` 设成局域网或 Tailscale 地址时，同理：从本机自己的这个地址来的才算本机，局域网里别的机器不算。

## 关闭

停隧道、删隧道和它的 DNS 记录（Cloudflare）、清 `public.origin`。自己的地址只清 `public.origin`，反代那边不动。

## 隧道

cloudflared 由 Iridium 跑，不再装成单独的系统服务（以前 Mac 是 launchd 任务、Linux 是 systemd 用户单元，Windows 没有）：

- 按托管进程那一套起（`platform.Launcher`，同 agent；单元名 `iridium-tunnel-<状态目录的哈希>`，同一账户的两个 Iridium 各一个）：经 `iridium tunnel <cloudflared> …` 跑 cloudflared（Mac、Windows 的监管要求单元的第一个程序是 iridium）。Iridium 每 5 秒看一次 `public.json`：有隧道而单元不在就起，没有了就停；cloudflared 退出了下次就再起。`ir public` 写完、删掉 `public.json` 后经 `POST /v1/internal/public/tunnel` 让它当场对上。
- Iridium 重启、更新时隧道不断；Iridium 停了隧道照跑（外面看到 Cloudflare 的错误页，同以前），`ir public off` 才停它。
- 配置照旧：`tunnel login` 拿的凭证建隧道，`config.yml` 写转发（转到 `127.0.0.1:<端口>`，Host 改成公网主机名，其余 404），`cloudflared tunnel --config config.yml run`。不改成在 Cloudflare 后台建隧道、贴令牌的方式。
- Windows：下载 `cloudflared-windows-<架构>.exe`，放在状态目录的 `cloudflared` 下。
- 旧的系统服务：`public.json` 里还记着它的（`unit`），Iridium 先起自己的隧道（Cloudflare 允许同一条隧道几个连接同时在），再停掉、删掉旧的，`unit` 清空。不重新授权，地址不变。

## 更新不断连

以前更新重启时，端口有几秒没人听，经隧道来的请求被拒，手机上看到的是 Cloudflare 的错误页。改成重启时把监听的端口（和 `ir` 用的 unix socket）交给新进程，请求在内核里排队，等新进程开好库就接着答，外面只是慢了几秒。

重启前先正常收尾：停 Accept（不关端口）、关库和连接（以前只有 Linux 的 systemd 那条会收尾，Mac、Windows 的 exec/Exit 直接跳过）。然后：

- **Linux、Mac**：原地 exec 新二进制，端口的描述符清掉“exec 时关闭”、编号放在环境变量里，新程序 `net.FileListener` 接过去。PID 不变，systemd、launchd 不算重启。Linux 以前是 `systemctl --user restart`，改成 exec；只有更新改了服务单元文件时才照旧 restart。守护进程的锁是 flock，exec 时随描述符关掉，新程序重新拿。
- **Windows**：起新进程（同以前），用 `WSADuplicateSocket` 把端口复制给它，新程序 `WSASocket` + `net.FileListener` 接过去，回一声后旧进程才关自己那份、退出。顺序要紧：先停 Accept（设过去的截止时间），`File()` 之后再调一次 `Fd()` 把它从旧进程的完成端口上摘下来（不然新进程报“参数错误”），等新进程回话再关（不然端口真没了）。

实测（2026-11-30，新进程开库 3 秒，期间每 100 ms 一个请求）：

| | 以前 | 交接端口 |
|---|---|---|
| Linux（systemd） | 30 个被拒 | 0，一个请求多等 2.9 秒 |
| Mac（arm64） | 29 个被拒 | 0，一个请求多等 2.9 秒 |
| Windows | 没单独测（同样有空档） | 0，一个请求多等 3 秒 |

限制：排队不能超过 cloudflared 等源站的时间（30 秒）。平常的更新几秒，大的迁移可能超过，那时照旧出错页。

## 接口

步骤在守护进程里跑（`public.Flow`），记在状态目录的 `cloudflared/flow.json`；页面关了照样往下走，停在出错或要回答的那一步。

- `GET /v1/internal/public`：`PublicState`，加了方式（`method`）、隧道在不在跑（`tunnel`）、步骤（`flow`：每一步 `key`、`state`（wait、run、ask、done、fail）、`note`；授权链接 `link`；问子域名时 `ask` 和 `domain`；自己的地址时本机地址 `local`）。事件里的 `public` 是同一份，只给信任的人本人。信任的人发起的回合里的 agent 可读（`GET`）。
- `POST /v1/internal/public/local`：本机窗口的入口（一次性链接和本机 cookie），只限主机自己的 `ir`（socket，本人），信任的网页登录也不行：经网络要本机 cookie 就又是那个洞。`GET /_ir/local?code=` 换 cookie，只在本机地址、没有转发头时答。
- `POST /v1/internal/public/flow {method, host?|url?}`：开始或接着做；`POST …/flow/answer {host}`：回答子域名；`POST …/flow/retry`：从停下的那一步接着做；`DELETE /v1/internal/public`：关闭。只有本人（网页上管理的登录，或主机上本人的 `ir`）。
- 外网检查：`/_ir/health?probe=<随机串>`，检查进行中这个串有效，不管 Host 都回答 `{ok, probe, outside}`；`outside` 为否（回环或本机地址、没有转发头）就不通过。
- 子域名撞名：用授权时拿到的令牌查 Cloudflare 的 DNS 记录，指向本机这条隧道的复用，别的不动、再问名字。关闭时删的也只是指向这条隧道的那条记录。
