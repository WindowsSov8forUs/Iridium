# 部署

在一台 Linux 机器上，以普通用户装 Iridium。照 Rhodium 的做法：用户级 systemd 服务 + linger。

## 位置

| 东西 | 位置 |
|---|---|
| 程序 | `~/.local/opt/iridium/iridium`；`~/.local/bin/ir` 链到它 |
| 配置 | `~/.config/iridium/config.json` |
| 状态（库、托管进程的输出、上传兜底） | `~/.local/state/iridium/` |
| 服务 | `~/.config/systemd/user/iridium.service`，听 `127.0.0.1` 上从 7650 起第一个空闲端口 |
| 隧道（`ir public` 建） | Iridium 按托管进程跑，凭证在状态目录；不碰系统的 cloudflared |

## 装和升级

从 Release 装（一个二进制，网页在里面）：

```sh
curl -fLO https://github.com/kumoSleeping/Iridium/releases/latest/download/iridium-linux-amd64.tar.gz
tar xzf iridium-linux-amd64.tar.gz
./iridium install -now     # 复制到 ~/.local/opt/iridium、链 ~/.local/bin/ir、写服务并启动
```

- ARM 机器换成 `iridium-linux-arm64.tar.gz`。`-prefix`、`-bin` 改位置。
- 之后升级：打开设置时查新版，常规稳定版服务端手动点“更新”（`POST /v1/internal/update`，仅 `admin[bash]`）；开启 Beta 或 Link 同步更新时自动跟进，桌面端预下载与完整策略见 `docs/api.md`“更新”。进不了设置时在那台电脑上重跑安装脚本（只换程序，按 Release 的 SHA256SUMS 校验），再 `systemctl --user restart iridium`。

从源码装：

```sh
git clone https://github.com/kumoSleeping/Iridium && cd Iridium
scripts/deploy.sh                          # 构建网页和程序、装好、写服务单元
systemctl --user enable --now iridium.service
```

- 要 Go 1.27 和 Node 24（npm）。
- `deploy.sh` 不启动没在跑的服务；在跑的会重启到新版本。托管的 agent 不受影响。
- 之后升级：拉代码，再跑一次 `scripts/deploy.sh`；或者在设置里点“更新”（装 Release 里的版本）。

## 发版

推一个 `v*` 标签，`.github/workflows/release.yml` 构建网页、跑测试，`scripts/release.sh` 出 `iridium-{linux,darwin}-{amd64,arm64}.tar.gz`（静态、去符号）和 `SHA256SUMS`，Release 说明里带大小表。本地试：`scripts/release.sh v0.0.0 /tmp/rel build`（先 `npm run build`）。

CI 里每个平台一台 Linux 机器同时编（`release.sh … build`，`PLATFORMS` 只给自己的，纯 Go 交叉编译），检查另几台。macOS 的两台另把二进制包成 Iridium.app，用 `rcodesign`（0.29.0，按钉死的 sha256 下载）以 Iridium 自己的证书签名（Secret `MACOS_SIGN_PEM`，见 `app.md`“构建”；没有这个 Secret 时临时签名）。原先 macOS 在 Mac 机器上编和签，那台机器排队最长等过 45 分钟，整个发版跟着等，所以不用了（2026-12-11）。安卓的 APK 在另一台上由 `scripts/android.sh` 构建和签名（Secret `ANDROID_KEYSTORE`、`ANDROID_KEYSTORE_PASSWORD`，见 `app.md`“安卓”），失败时照样发版，只是少了 APK。publish 把各份合起来，`release.sh … finish` 出说明、`SHA256SUMS` 和安装脚本。签名失败照样发版，只是少了 .app；编译失败不发。

### 增量（kumo，2026-12-11）

每个平台的程序另出一个补丁 `iridium-<系统>-<arch>.patch`：拿上一版的程序当字典，`zstd -19 --long=27 --patch-from` 压出来（`release.sh … patch`）。上一版：beta 是它前面最近的 beta 或正式版，正式版是上一个正式版（`release.yml` 的 `version` 给 `from`）。实测一个提交的改动 1.5 MB 左右、几十个文件的 3.6 MB，完整包 22 MB；`-19` 每台多约 25 秒（`-12` 只要 1.5 秒，但补丁大一倍左右）。补丁超过本版压缩包的 60% 就不要；拉不到上一版、算不出来，这一版就只有完整包，照发。说明里写补丁从哪一版来（`<!-- iridium:from b.… -->`）和每个平台程序的 sha256（`<!-- iridium:bin linux-amd64 … -->`），`SHA256SUMS` 里也有补丁。名字里带点，旧版 Iridium 不当它是哪个平台的下载（`update.assetPlatform`），照旧下完整包。客户端怎么用见 `docs/api.md`“更新”。

## linger：必须开

没开 linger，账号退出登录后服务、托管的 agent、隧道都会停，重启后也不会自己起来。

- `deploy.sh` 会先试 `loginctl enable-linger`（有的系统不用 root）。
- 不行就要 root 跑一次：`sudo loginctl enable-linger <用户>`。
- 检查：`loginctl show-user <用户> -p Linger` 应为 `yes`。

## 上公网（可选）

```sh
ir public        # 在真正的终端里跑；网页的设置里只看状态
```

1. 选方式：Cloudflare（要一个托管在 Cloudflare 上的域名），或自定义域名（反代、Tailscale Funnel 等，指向 `ir status` 显示的本机端口；新实例从 `7650` 起取空闲端口）。
2. Cloudflare：打开它给的登录链接选域名，填子域名（默认 `ir`），它建隧道、加 DNS、跑隧道。自定义域名：填地址。
3. 外网检查通过后才开 Passkey。
4. `ir invite` 拿邀请，手机打开，起名、注册 Passkey。

撤掉：`ir public off`（Cloudflare 的隧道和 DNS 记录一起删；若曾开启 `listen all` 直连，还须再跑 `ir public listen local` 恢复仅回环监听）。细节见 `docs/public.md`。

## 检查

```sh
systemctl --user is-active iridium.service      # active
ir status                                       # 查看实际监听地址与端口（新实例从 7650 起）
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:<端口>/   # 200
ir api channel.list
```

## 停和卸载

```sh
systemctl --user disable --now iridium.service
ir public off                                    # 如果上过公网
rm -r ~/.local/opt/iridium ~/.local/bin/ir ~/.config/systemd/user/iridium.service
```

配置和状态目录留着，要彻底删再手动删 `~/.config/iridium` 和 `~/.local/state/iridium`。agent 自己的对话记录不动。

每个会话的 agent 有自己的临时目录（`TMPDIR`）：状态目录下的 `t/<8 位>`，停止再启动仍是同一个，停止满 3 天或会话删除后清掉。说过的每句话是谁发的（`inputs`）不按时间清理；更新或重启时还在跑的 `ir sh` 命令继续跑完，超过 24 小时才停。

## macOS

同一个二进制（`iridium-darwin-arm64.tar.gz`，Intel 用 `-amd64`），位置同上，只是服务换成 launchd：

| 东西 | 位置 |
|---|---|
| 服务 | `~/Library/LaunchAgents/iridium.plist`（LaunchAgent，登录后起，挂了重起），日志 `~/Library/Logs/iridium.log` |
| 隧道服务 | `~/Library/LaunchAgents/iridium-cloudflared.plist`；cloudflared 用 PATH 里的（brew），没有就下 `cloudflared-darwin-*.tgz` |
| 托管进程 | 每个 holder 一个自己的监管进程（新会话，交给 launchd），记录在 `~/.local/state/iridium/units/`；daemon 重启、更新不影响 |

- 装：`./iridium install -now`（写 plist，`launchctl bootstrap gui/<uid>`）；ssh 进来、没在桌面登录时用 `user/<uid>` 域。
- 检查：`launchctl print gui/$(id -u)/iridium`；停：`launchctl bootout gui/$(id -u)/iridium`，再删 plist。
- 没有 linger：账号要在桌面登录着（或开自动登录）。
- 服务的 `PATH` 写在 plist 里，是 `ir start` 那一刻的。应用刚开机时可能等不到登录 shell（限 8 秒），手里只有 launchd 的 `/usr/bin:/bin:/usr/sbin:/sbin`：这时 `ir start` 写之前、运行时起来时各再向登录 shell 要一次（限 30 秒），不然这台电脑上跑的命令找不到 node、pnpm（StarFreedomX，2026-12-24）。
- 发现正在跑的 agent 用 sysctl / proc_info，不靠 `/proc`。
- 自更新、`iridium push` 都是写新文件再改名，不改正在跑的二进制。`iridium node new` 只支持 Linux。

## 容器里（没有 systemd）

机器的 init 不是 systemd（`/run/systemd/system` 不在），或没有用户管理器（`$XDG_RUNTIME_DIR/systemd/private` 不在）时，托管进程同 macOS：各自一个监管进程，文件在 `state/units`，守护进程重启、更新后接着找到它们（`platform.Detached`，`cmd/iridium/launcher_linux.go`）。不用写 `systemd-run`、`systemctl` 的替身。

- `docker run --init`：监管进程交给容器的 1 号进程，要有人回收。
- 二进制、配置、状态都是容器自己的：不挂宿主机的配置和状态目录（节点名、密钥会和宿主机的撞上），二进制放在可写的位置（同步更新要替换它）。二进制只叫 `ir` 也行：`hold`、`tunnel` 照样是守护进程的。

## 装到另一个账号或机器

- 本机另一个账号：`iridium node new <账号>`（要 root 一次：能 sudo 用 sudo，否则 su 问 root 密码），建账号、开 linger、放 ssh 密钥、装好启动；之后 `iridium push -i ~/.ssh/iridium_<账号>_ed25519 <账号>@localhost` 换成这个二进制。
- 别的机器：`iridium push <用户@主机>`（那边能 ssh 进去、平台一样）。

## 测试实例

`scripts/push-test.sh`：构建工作区（版本由 `scripts/version.sh` 算，比上一个 Release 新、比下一个旧），第一次用 `iridium node new ir -listen 127.0.0.1:7811`，之后 `iridium push`。`NODE`、`PORT`、`NO_WEB=1` 可改。主实例不推。

## 测试部署

`scripts/test-deploy.sh up|down`：装到临时目录、临时状态，用假 agent，单元名 `iridium-test-deploy-*`，随机端口。不碰正式服务。

## 为系统预留

所有 agent、它们启动的服务和本机终端命令（`ir sh`、网页终端）合在独立资源组里（`internal/reserve`），总占用上限为整机扣除预留后的余量；Iridium 主进程、隧道和系统在其外：

- **Linux（systemd）**：统一放入 `iridium-work-*.slice`（设置 `MemoryMax` / `CPUQuota`）；CPU 争用时先按人平分，再按该人的 agent 与服务平分（无人使用的算力可借给他人）；内存超限时仅在 slice 内先杀 agent 派生进程，再杀服务。`/tmp` 内存盘写入计入对应 slice。
- **Windows**：使用嵌套 Job Object，CPU 公平调度规则相同，内存达上限后不再继续分配。
- **macOS / 无 systemd Linux**：以低优先级（`nice` 10）运行，不设 CPU 硬上限；macOS 每 3 秒巡检一次内存，超限时结束 agent 派生的最大进程。
- **默认值与配置**：默认预留内存为整机 1/4（2–6 GB，不超过一半），CPU 为 8 核及以上留 2 核、2–7 核留 1 核、单核不留；可在设置 › Iridium 调整，或写配置项 `reserve.memoryMB`、`reserve.cpuCores`（省略为自动，`0` 为不预留）。更新前已启动的进程在下次启动后纳入。
