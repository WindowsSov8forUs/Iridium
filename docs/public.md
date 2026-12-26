# 公网访问

让外面的浏览器用上这台电脑的 Iridium。两样设置，没有单独的开关（kumo #599、#603，2026-12-16）：

- **监听**（`listen`）：`127.0.0.1:<端口>`（默认）只有本机连得到，给本机的隧道和反代用（Cloudflare Tunnel、本机 frpc、Nginx/Caddy、Tailscale Serve）；`0.0.0.0:<端口>` 别的机器也连得到：公网 IP 直连、局域网、别的机器上的反代。改了当场换监听，不重启。新装的实例从 7650 起取第一个空闲端口（`config.FreeListen`）；已有的照配置里的。
- **公网地址**（`public.origin`）：外面打开的地址，`http://IP:端口` 或 `https://域名`。签发链接带上它；是 `https://` 域名（或回环名）时还能绑 Passkey（`docs/web.md`）。

**谁要登录**由这两样推出（`config.Gated`）：填了公网地址，或监听不在回环上，除本机窗口外一律用签发链接（`ir invite`）登录，任何 Host，HTTP 或 HTTPS；两样都没设，只有本机，别的一律 421。

每台电脑都能各开一个：本机对外开放的同时，也能接入别处的 Iridium，不冲突。

## Cloudflare 隧道

没有公网 IP 时可选。Iridium 下载 cloudflared、浏览器授权、建隧道和 DNS、跑隧道，完成后把隧道的 `https://` 地址设为公网地址。隧道转到 `127.0.0.1`，不用切 `0.0.0.0`。

- 地址必须固定：Passkey 绑在域名上，换了地址全部作废。所以不用 trycloudflare 这类临时地址。
- 不做：项目方代发子域名（要运营服务、防滥用）。

## 步骤

步骤由 Iridium 记着，做到哪一步记到哪一步：中途离开（关页面、Ctrl+C、换个入口）再回来，从断的那一步接着做。哪一步出错就停在哪一步，重试只重做这一步。

1. **cloudflared**：没有就从 GitHub 下最新版，校验后放进状态目录。显示版本，下载中写“下载中 37%”。
2. **授权**：`cloudflared tunnel login`，在浏览器里选域名。自动打开浏览器，链接同时给出（可复制、再开；远程 ssh 时在自己电脑上开）。完成后显示域名。
3. **子域名**：默认 `ir`，确认后往下走。已有同名 DNS 记录：是本机这条隧道的，直接复用；别的记录不覆盖，只能换名字（行变红，“已有 DNS 记录”）。
4. **隧道**：建隧道 `iridium-<机器名>`、加 DNS 记录，由 Iridium 跑起来（见“隧道”），连上后写“已连接”。
5. **外网检查**（见下）。

### 外网检查

只在 Cloudflare 隧道的步骤里做。从外网请求 `<地址>/_ir/health?probe=<随机串>`，三关都过才算通：

- **能到**，而且是 HTTPS。不通写原因：超时、不可达 502、不是 HTTPS。
- **是这台 Iridium**：回答里带着这次的随机串。否则“不是这台 Iridium”。
- **认得出是外来的**：Iridium 回答它把这个请求看成本机还是外来（Host 不是回环名，或带转发头）。看成本机的写“无法区分外网请求”，直接拒绝，不给“仍然开启”：否则这条管道转进来的请求会被桌面窗口那条“回环当本机”的规则（`docs/app.md`“公网下的窗口”）放过，绕过 Passkey。
- **转发标明来源**（otae-c，2026-12-01）：再经公网地址发两次检查，Host 写成 `127.0.0.1:<端口>` 和监听的本机地址（`listen` 是具体地址时），不带转发头。哪次到了 Iridium 还被看成本机，就是保留 Host、不加头的转发器，写“转发未标明来源”（`forwarded_unmarked`），拒绝：这样的转发器后面，所有访客对限流、日志来说也都像本机。Cloudflare（Host 不对就不转）和加 `X-Forwarded-For` 的反代都能过。这一关不代替本机 cookie。

检查期间还没有公网地址，网页层只认回环名字的 Host：检查的那几十秒里，只为这个地址放行 `/_ir/health`。

**通过之后才设 `public.origin`**（这时 Passkey 才生效）；不通就什么都不改，本机照旧不用登录。最多等 3 分钟。

## 网页

设置 › Iridium › 公网访问，给本机 Master 和 `Member` 看、改：

- 一行“监听”，右边两个选项 `127.0.0.1`、`0.0.0.0`，后面是端口（kumo #573、#591：直接写地址，不另起说法）。
- 一行“公网地址”，输入框和复制键，改了才出“保存”。
- Cloudflare 隧道：没开时一行入口，开通中显示步骤，开着时状态和“停用隧道”。
- 经公网地址来的，清空地址、停用隧道和切监听都不能做（kumo #60、#297，按钮置灰）：可能断掉自己进来的这条路。
- 要登录时（`Gated`）成员组末尾有“邀请”一行。

## 桌面应用

应用“设置 › 此电脑”的“公网访问”一行只是状态和跳转：开着显示地址和复制键；地球键点了主窗口切到本机的网页，打开设置（`#/settings/ir`）。

## 命令行

```
ir public                                # 状态和一次性本机链接；只有本机时问方式
ir public listen local|all               # 127.0.0.1 或 0.0.0.0，端口不变
ir public url <地址>                     # 设公网地址（没写协议按 https）
ir public cloudflare [--host ir.example.com]
ir public off                            # 清公网地址；有 Cloudflare 隧道时连隧道一起删；监听不变
```

- 不带参数、只有本机时问方式：1 Cloudflare 隧道，2 公网地址，3 监听 0.0.0.0。
- 打印：监听、公网地址、隧道状态，最后一行“登录”：`签发链接（ir invite）` 或 `仅本机`。
- 要登录时，本人跑 `ir public`（不是 agent）还打一行“本机”：本机浏览器用的一次性链接（2 分钟、一次），见“本机窗口”。
- Cloudflare 隧道的步骤：终端里每一步同一行原地更新，出错停在那一步，退出码非 0，再跑一次接着做。
- 谁能跑：改地址、改监听只有本机 Master 和 `Member` 本人，在终端里（agent 不能代跑）或经 API，经公网地址来的也行；只有清地址和切监听不能经公网地址本身做（kumo #60、#297）。看状态他们回合里的 agent 也能。
- 这台 Iridium 自己网页里的终端只能看（kumo #73）：`ir` 把 `IRIDIUM_TERM` 放进请求头 `X-Iridium-Term`，它是这台的终端就拒绝。

## 本机窗口

要登录时（`Gated`），本机的窗口照旧不用登录：Host 是回环名、本机地址或私网地址，来源同样，没有转发头，**并且**带着本机 cookie `ir_local`。

- 只凭地址和头不够（otae-c，2026-12-01）：不加转发头、保留 Host 的转发器（TCP 模式的 frp、socat、`ssh -R`、没开 `forwardfor` 的 HAProxy）后面，外网的人写 `Host: 127.0.0.1` 就和本机一样，而这种转发器正是对外开放的常见用法。
- 没有 cookie 的，和外面的人一样到登录页。局域网、Tailscale 里别的机器也是，用签发链接登录（kumo #158、#603）。
- cookie 的值是状态目录里 `local-window` 文件的密钥（0600，没有就生成）。怎么拿到：
  - 桌面应用经本机 socket 拿（`POST /v1/internal/public/local`，只给主机自己的 `ir`，agent 不行），在建页面前设好。“此电脑”永远是 `http://127.0.0.1:<端口>`。
  - 只有本机时，本机窗口（回环名）访问时顺带拿到：那时它本来就是主机，这样从网页上设地址或切监听后不掉线。
  - 别的本机浏览器（包括 `ssh -L` 过来的）：在这台电脑上运行 `ir public`，打开它打印的“本机”链接（`/_ir/local?code=…`，2 分钟内、只能用一次；错的、用过的、过期的一律 403）。
- 对外开放时不换密钥：带不进没当过主机的人；换了反而让正在设置的窗口掉线。删掉这个文件（下次打开网页层时）就换。
- 只有本机时不要 cookie：监听在回环上，连得到的只有本机。在这种模式前面自己接转发器又不填地址，外网的人就是本机，这是用户自己的事；要从外网用就填地址或监听 0.0.0.0。

## 关闭

清 `public.origin`；有 Cloudflare 隧道时停隧道、删隧道和它的 DNS 记录。监听不变。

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

- **Linux、Mac**：原地 exec 新二进制，端口的描述符清掉“exec 时关闭”、编号放在环境变量里，新程序 `net.FileListener` 接过去。PID 不变，systemd、launchd 不算重启。Mac 上用 `posix_spawn`（`POSIX_SPAWN_SETEXEC`）代替 exec，并让进程自己担责：普通 exec 之后，系统仍按最初启动的程序文件查隐私权限，那个文件更新时已被挪成 `iridium.prev`，录屏会以这个名字重新要授权（2026-12-22）。Linux 以前是 `systemctl --user restart`，改成 exec；只有更新改了服务单元文件时才照旧 restart。守护进程的锁是 flock，exec 时随描述符关掉，新程序重新拿。
- **Windows**：起新进程（同以前），用 `WSADuplicateSocket` 把端口复制给它，新程序 `WSASocket` + `net.FileListener` 接过去，回一声后旧进程才关自己那份、退出。顺序要紧：先停 Accept（设过去的截止时间），`File()` 之后再调一次 `Fd()` 把它从旧进程的完成端口上摘下来（不然新进程报“参数错误”），等新进程回话再关（不然端口真没了）。

实测（2026-11-30，新进程开库 3 秒，期间每 100 ms 一个请求）：

| | 以前 | 交接端口 |
|---|---|---|
| Linux（systemd） | 30 个被拒 | 0，一个请求多等 2.9 秒 |
| Mac（arm64） | 29 个被拒 | 0，一个请求多等 2.9 秒 |
| Windows | 没单独测（同样有空档） | 0，一个请求多等 3 秒 |

新进程拿到锁就接过端口开始答，不等开库和升级步骤（`server.Front`，2026-12-07）：准备好之前是“启动中”，好了原子地换成真正的处理（同一个 `http.Server`，不重新监听）。启动中 TCP 上：

- 浏览器打开任何页面（GET、Accept 含 `text/html`）：一张自带样式的页（Iridium 的标、星球、一排等待的小格（星球画不出来时是一个词“更新中 / Updating”；开机等普通启动也是它）、跟随主题），只另取星球的两个脚本（`/_ir/planet.js`、`/_ir/planet-engine.js`，地址带内容的 `?v=`，可长期缓存），CSP 只放行它自己的内联样式和脚本（哈希）和这两个，`no-store`，不透露这个实例的任何东西。每 500 ms 问一次 `/_ir/health`，答的不是“启动中”（隧道的 5xx 不算）就重新载入同一地址（保留 `#`）。
- `/_ir/health`：503 `{"ok":false,"starting":true}`；其余（API、事件流、WebSocket、Bearer）：503 `{"code":"starting"}`；都带 `Retry-After: 1`。执行端、应用的跨服事件流和 Link 主连接见到它每秒重连一次，不加长间隔。
- unix socket（`ir`）：请求挂着等，好了就答，同以前在内核里排队一样；启动失败则 503。
- 开着的网页：事件流断开时问的 `/v1/meta` 答 503 `starting`，连接信号写“更新中”，不写“断开”，按提示 1 秒后重试。普通断线仍等 3 秒。
- 升级遮罩下（`web/src/upgrade.ts`）：断线后事件流不再重连，底下的页面停住不动；新版本就绪后，先取好它首屏和主页的文件，再重新加载。“启动中”页同样先取文件。遮罩里的星球在自己的线程里画，不占页面主线程。

旧进程收尾后，把新进程启动要读的东西从内存存成一份，新进程直接用，读过就删（状态目录的 `start.json`，2026-12-25）：已结束的会话、别的 Iridium 上的会话的最后状态、各人的未读。以前这些从几千个小文件和数据库里读，系统缓存被挤掉后要十几秒。

- 还在跑的会话不在里面，照常读。未读先照旧进程数的显示，开始服务后重新数。
- 不是留给这个程序的（中间运行过别的版本、存的字段或数据库版本不同、有升级步骤要跑）就不用；没有这份（崩溃、断电）也一样照旧全读，只是慢。
- 已结束的会话，记录没变的启动后不再重读，打开时才读。以前每次启动在后台读一遍全部记录，正好把下次启动要的小文件挤出缓存。

限制：在内核里排队的只剩旧进程收尾到新进程拿到锁这一段，超过 cloudflared 等源站的时间（30 秒）才出错页；开库和升级再久，浏览器看到的都是“更新中”。

## 接口

步骤在守护进程里跑（`public.Flow`），记在状态目录的 `cloudflared/flow.json`；页面关了照样往下走，停在出错或要回答的那一步。

- `GET /v1/internal/public`：`PublicState`：`gated`（谁要登录，推出来的）、`origin`、`listen`、`listenAll`，加了方式（`method`）、隧道在不在跑（`tunnel`）、步骤（`flow`：每一步 `key`、`state`（wait、run、ask、done、fail）、`note`；授权链接 `link`；问子域名时 `ask` 和 `domain`；自定义域名时本机地址 `local`）。事件里的 `public` 是同一份，只给本机 Master 和 `Member`。他们回合里的 agent 可读（`GET`）。
- `POST /v1/internal/public/local`：本机窗口的入口（一次性链接和本机 cookie），只限主机自己的 `ir`（socket，本人），非访客的网页登录也不行：经网络要本机 cookie 就又是那个洞。`GET /_ir/local?code=` 换 cookie，只在本机地址、没有转发头时答。
- `POST /v1/internal/public/flow {method, host?|url?}`：开始或接着做；`POST …/flow/answer {host}`：回答子域名；`POST …/flow/retry`：从停下的那一步接着做；`DELETE /v1/internal/public`：关闭；`PUT /v1/internal/public {origin, listenAll?}`：给了 `listenAll` 只切监听，否则设公网地址（空为清掉）；`POST …/tunnel` 同。只有本机 Master 和 `Member` 本人，哪里来的都行；清地址（`DELETE`、`PUT` 空地址）和切监听不能经公网地址本身，`Me.viaPublic` 告诉网页这次请求是不是经公网地址来的（按钮置灰）。这台网页终端里的 `ir` 都不行。
- 外网检查：`/_ir/health?probe=<随机串>`，检查进行中这个串有效，不管 Host 都回答 `{ok, probe, outside}`；`outside` 为否（回环或本机地址、没有转发头）就不通过。
- 子域名撞名：用授权时拿到的令牌查 Cloudflare 的 DNS 记录，指向本机这条隧道的复用，别的不动、再问名字。关闭时删的也只是指向这条隧道的那条记录。
