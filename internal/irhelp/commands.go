package irhelp

// Each admin command's -h / --help (kumo #76): how it is written, what it does step by step, and
// a few examples. In the language of the command's own messages.
var commands = map[string]string{
	"invite": `用法：ir invite [名字] [--admin] [--bash] [--all] [--harness <种类,…>] [--for <账号>]
  生成一次性邀请链接（10 分钟有效，用一次）。需要先开启外网访问（ir public）。
  不带 --for 时签发新账号邀请；不传权限参数时账号没有任何权限；
  单传 --bash 会自动授予全部 Harness；单传 --admin 会自动授予全部 Harness 与全部群组（显式传 --harness 时不再从 --admin 推断全部群组）。
  对方接受前后都能在“设置 › 成员”修改。
  --admin        授予管理权限（含本机终端；未指定 --harness 时含全部 Harness 与全部群组）
  --bash         授予本机终端权限（未指定 --harness 时含全部 Harness）
  --all          授予全部群组访问权限
  --harness <种类,…>  可用的 Harness，如 claude,codex；all 为全部
  --for <账号>   为已有账号签发新设备一次性登录链接（不能与名字或权限参数同用）
例子：
  ir invite                     生成没有权限的新账号邀请链接
  ir invite alice --all         邀请 alice 访问全部群组
  ir invite alice --harness claude,codex
                                邀请 alice 使用 Claude 和 Codex
  ir invite alice --admin       邀请 alice 并授予管理员权限
  ir invite --for kumo          为已有账号 kumo 生成新设备登录链接
`,
	"link": `用法：ir link <地址> [--share | --both] [--member]
      ir link ls
      ir link accept <码|ID> [--member]
      ir link deny <码|ID>
      ir link ask <节点>
  与另一台 Iridium 建立 Link。默认使用对方；--share 共享本机；--both 双向。
  发出申请后显示确认地址和码，等待对方接受、拒绝或过期（10 分钟）。
  两边默认都是 0 权限。--member：给予对面的账号本机管理权限（文件、终端、成员），
  不含群组和 Harness；发起时须配合 --share 或 --both（不能用于默认“使用对方”），ir link accept 可单独加 --member。
  以本机 Master 的账号操作；本机没有账号时只能用 --share。
  ls        待接受的申请和已有的 Link
  accept    接受申请，码由发起方提供，ID 见 ls
  deny      拒绝申请
  ask       向已连接的节点申请管理权限，待对方批准
例子：
  ir link https://ir.example.com                    使用对方
  ir link https://ir.example.com --share --member   共享本机，给予确认的账号管理权限
  ir link accept 3f9c…                              接受，对方为 0 权限
`,
	"master": `usage: ir master [<login>]
  The Master of this Iridium: full Member rights, and no other Member removes or changes it.
  No login: who it is now. A login (its name or <node>/<login>): that one from now on; only a
  person at this machine's own terminal sets it.
examples:
  ir master              who is Master now
  ir master kumo         kumo is Master
`,
	"public": `用法：ir public [cloudflare [--host <地址>] | url <地址> | listen <local|all> | off]
  本机的公网访问。开着：地址、方式、状态和一次性本机链接。关着：先问方式，再按步骤开通
  （cloudflared、授权、子域名、隧道、外网检查），每步一行；出错停在那一步，再跑一次接着做。
  开、关、换方式由本机 Master 或 Member 在终端里执行；这台 Iridium 自己网页里的终端只能看。
例子：
  ir public                                    看状态；关着时按步骤开通
  ir public cloudflare --host ir.example.com   经 Cloudflare 隧道，用这个地址
  ir public url https://ir.example.com         自己的地址（反向代理、Tailscale Funnel 等）
  ir public listen all                         监听 0.0.0.0（局域网或公网 IP 直连）
  ir public listen local                       仅监听 127.0.0.1
  ir public off                                关闭公网地址与受管隧道（不改 listen；开过直连须再跑 ir public listen local）
`,
	"run": `用法：ir run [--secret 名,…] -- 命令 参数…
  带凭据跑一条命令：参数里的 {{名}} 换成值，{{file:名}} 换成存着值的临时文件（命令结束就删）；
  用到的凭据也按名字放进环境变量。输出里的值打码，退出码照命令。
  凭据按它的名单：不在名单上的回合，每次要它的 Master 或 Admin 批。
例子：
  ir run -- git push https://x:{{GITHUB_TOKEN}}@github.com/kumo/foo
  ir run --secret NPM_TOKEN -- npm publish
  ir run -- curl -H "Authorization: Bearer {{API_KEY}}" https://api.example.com
`,
	"github": `usage: ir github [credential get|store|erase | gh …]
  The GitHub logins available to this turn's active permission holders (* the sole active one).
  What an agent's git and gh run through (Iridium puts them in its environment): git's credential
  helper, and gh. When 2 or more holders have bindings, set IR_GITHUB_USER=<name or @login>.
examples:
  ir github                    the bound logins, * this turn's
  ir github gh pr list         gh as this turn's person
`,
	"login": `usage: ir login [<address>] [--as <name>] | ir login link <login>
  No address: this terminal as a login of this Iridium (till then ir here speaks as no one);
  --as picks one. An address: this terminal logged in at that Iridium: open the page it prints
  on a device logged in there and pick the number it shows.
  link: a one-time link (10 minutes) that logs one more device in as <login>; it needs the
  public address, and a person at this machine's own terminal (not this Iridium's web terminal).
examples:
  ir login                          this terminal as a login here
  ir login ir.example.com           this terminal at another Iridium
  ir login link kumo                a device link for kumo
`,
	"logout": `usage: ir logout [<address>]
  No address: this terminal as no one here again. An address: its login there ended.
examples:
  ir logout
  ir logout ir.example.com
`,
	"start": `usage: ir start [--headless] [--no-server]
  ir as this computer's service (at login too): the binary placed, the service written and
  started (again), then its window unless --headless. --no-server: no Iridium of its own here,
  only the ones it joins.
examples:
  ir start                 the service and the window
  ir start --headless      the service alone (a server)
`,
	"stop": `usage: ir stop
  The service stopped and taken away; the settings, the binary and the state kept.
examples:
  ir stop
`,
	"status": `usage: ir status
  The version, the service, and what runs here.
examples:
  ir status
`,
	"server": `usage: ir server on|link|off
  This computer's own Iridium mode; the service follows at once:
    on    full server (local web UI + Link + Unix socket)
    link  headless Agent Link daemon (Unix socket + outbound yamux Link, zero TCP/web)
    off   no local daemon (lightweight computer connections / Computer Use only)
examples:
  ir server off            lightweight connections only, zero SQLite daemon
  ir server link           host local Agents via Link with no web server
  ir server on             full web server
`,
	"serve": `usage: ir serve [--mode full|link] [--no-server]
  What ir start runs, in this terminal, till it closes. --mode link serves the Unix socket
  and outbound Agent Links only, opening no TCP port or web UI.
examples:
  ir serve
  ir serve --mode link
`,
	"app": `usage: ir app
  Iridium's window (the desktop app); one open already comes forward.
examples:
  ir app
`,
	"computer": `usage: ir computer join <address> [--name <name>] [--roots a,b] [--no-shell] [--cu] [--proxy] | ls | leave <address>
  join: connect this machine to that Iridium as a lightweight computer connection (files, shell,
  and/or Computer Use with --cu, requiring no local server): it prints a code, a person there
  allows it; --name its name there (default: the host name), --roots the folders it gives,
  --no-shell no command lines, --cu enable Computer Use, --proxy its updates through that Iridium.
  ls: the Iridiums joined. leave: not joined there any more.
examples:
  ir computer join ir.example.com
  ir computer join ir.example.com --no-shell --cu
  ir computer join ir.example.com --name mac --roots ~/code
  ir computer ls
  ir computer leave ir.example.com
`,
	"ipo": `usage: ir ipo <phone>@<node> [--no-image] [--session name] [--no-zones] [--force] [--save path] [<script> | <<'EOF']
  View and operate an added Android phone (for computers use ir icu).
  Runs the script the ipo tool takes and prints its text; CLI flags are --no-image / --no-zones / --force (--save writes the picture).
  Script, one command a line (no wait/sleep; actions wait to settle):
    shot, zoom <A..F|C4|U3|x,y,w,h> [--size N], ui,
    tap <target> [--double], hold <target> [--ms N], swipe <from> <to> [--ms N],
    scroll <target> <steps> (negative scrolls down to see more), type <ASCII text>,
    back, home, recents, key <name>, wake, apps [filter], open <package>.
`,
	"icu": `usage: ir icu [host@<node>|<name>@<node>] [--no-image] [--session name] [--no-zones] [--force] [--save path] [<script> | <<'EOF']
       ir icu on|off
  Iridium Computer Use: see and operate app windows on macOS, Windows or Linux, on this computer, a Link node's host or a computer connection with Computer Use on. on|off: this computer's own.
  Runs the script the icu tool takes and prints its text; --save writes the picture. An agent calls the icu tool, which gives it the picture.
  Script, one command a line: windows [--all], shot [--window ID], zoom A..F, click, hover, drag, down, move, up, scroll, type, key, display; no waiting is needed, each action returns with the window at rest. All with their options: ir cu --help.
  Input goes to the window alone, in the background. Click what is clear without a zoom, and judge each action by the picture.
examples:
  ir icu host@mac "windows"
  ir icu macbook@ir --save /tmp/shot.webp "shot --window 123"
  ir icu host@mac --no-image "click A2"
  ir icu host@mac "drag E3 C4 F9"
`,
	"see": `usage: ir see [--crop x,y,w,h] [--save path] [--max-width N] [--quality Q] <path...>
  Inspect or save 1..8 local or /@ir/ images (WebP-compressed locally).
`,
}

// Command is admin command name's help, "" none.
func Command(name string) string { return commands[name] }

// Wants: args (after a command's name) ask for its help: -h or --help before any "--".
func Wants(args []string) bool {
	for _, a := range args {
		switch a {
		case "--":
			return false
		case "-h", "--help":
			return true
		}
	}
	return false
}
