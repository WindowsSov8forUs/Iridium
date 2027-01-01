// Settings › 导览's handbook content (kumo #318, #320, #324, #336, #361, #394, #396, #398):
// written purely for users in a clear, approachable tone. Agents read internal/irhelp/guide.md via `ir api help guide`.

export type GuideChapterId = "home" | "setup" | "node" | "access" | "computer" | "link" | "secrets" | "storage";
export type GuideScenarioId = "q-share" | "q-where" | "q-computer" | "q-multiagent" | "q-remote" | "q-secrets" | "q-storage";
export type GuideTopicId = GuideChapterId | GuideScenarioId;

export type GuidePoint = {
  title: string;
  detail: string;
  tag?: string;
};

export type GuideCallout = {
  code: string;
  note: string;
};

export type GuideSection = {
  title: string;
  text?: string[];
  points?: GuidePoint[];
  callouts?: GuideCallout[];
};

export type GuideActionTarget = "me" | "ir" | "roles" | "computers" | "new:link" | "secrets" | "members" | "storage";

export type GuideAction = {
  target: GuideActionTarget;
  label: string;
};

export type GuideTopic = {
  id: GuideTopicId;
  title: string;
  tag: string;
  summary: string;
  highlights?: string[];
  lead: string;
  sections: GuideSection[];
  actions?: GuideAction[];
  related?: GuideChapterId;
};

export type GuideCompareRow = {
  dim: string;
  computer: string;
  link: string;
};

export type GuideContent = {
  tagline: string;
  definition: string;
  bridge: string;
  scenarios: GuideTopic[];
  chapters: GuideTopic[];
  compare: GuideCompareRow[];
};

const zh: GuideContent = {
  tagline: "Iridium（简称 Ir） 是一款符合你心中 AI 工作流大乱씨。！ 的软件。",
  definition:
    "支持 多位用户 × 多个计算节点 × 多台跨平台电脑 × 多种 Harness 真实 Agent × 多个 Guild / Channel × 任意设备浏览器随时接入——从本地终端到远端节点、从桌面端到手机浏览器，全维度协同收束进同一套 IM 界面。",
  bridge: "如果这一段看着有点专业，可以先挑一个你最关心的问题，直接看对应的那一部分：",
  scenarios: [
    {
      id: "q-share",
      title: "刚上手，怎么把 Iridium 分享给朋友一起用？",
      tag: "场景指引",
      summary: "发签发链接邀朋友直接登录，或把双方的节点用 Link 连起来。",
      lead: "取决于朋友自己有没有部署 Iridium：没有就配好公网访问发登录链接，有就用 Link 双向互联。",
      related: "setup",
      actions: [
        { target: "ir", label: "前往「设置 › Iridium」配置公网访问" },
        { target: "members", label: "前往「设置 › 成员」生成邀请链接" },
        { target: "new:link", label: "新建 Link（双方都有节点）" },
      ],
      sections: [
        {
          title: "情况一：朋友没有装 Iridium（最常见）",
          points: [
            {
              title: "第一步：让外网能访问你的节点",
              tag: "ir public",
              detail: "在「设置 › Iridium › 公网访问」或终端运行 ir public，按网络条件设好公网地址或监听 0.0.0.0（没有公网 IP 直接选 Cloudflare 隧道即可）。",
            },
            {
              title: "第二步：生成签发链接发给朋友",
              tag: "ir invite",
              detail:
                "在「设置 › 成员 › 邀请」或终端运行 ir invite 创建邀请链接，按成员卡逐项勾选管理成员、Harness 与群组（全部或指定），互不打扰。",
            },
          ],
        },
        {
          title: "情况二：朋友自己也装了 Iridium",
          points: [
            {
              title: "直接建一条双向 Link",
              detail:
                "在「设置 › Link › 新建 Link」填对方节点地址，打开生成的确认链接在对方节点登录确认（桌面应用同时登录双方节点时会自动完成）。建立后双方各自保留自己的节点、订阅与额度，同时在共享群组和频道里互相协作，无需再开额外账号。",
            },
          ],
        },
      ],
    },
    {
      id: "q-where",
      title: "已经做好共享准备，朋友该在哪里打开和使用 Iridium？",
      tag: "场景指引",
      summary: "浏览器点开链接就能用，也支持手机主屏、桌面应用和对方自己的节点。",
      lead: "共享准备好后，朋友不用折腾命令行，直接用浏览器、手机或桌面应用就能进入同一个工作空间。",
      related: "home",
      actions: [{ target: "members", label: "前往「设置 › 成员」管理邀请" }],
      sections: [
        {
          title: "几种进入方式",
          points: [
            {
              title: "浏览器直接打开签发链接（最快捷）",
              detail:
                "把你生成的签发链接发给朋友，对方在电脑或手机浏览器里点开、起个名字即可进入频道聊天与 @ Agent，无需安装任何软件。如果你配置了 https 域名，对方还可以在账号设置页里绑定通行密钥（Passkey），之后免输链接直接登录。",
            },
            {
              title: "桌面应用或手机主屏幕",
              detail: "在桌面应用中添加节点地址，或用手机浏览器将网页添加到主屏幕。要向服务器开放本机，请在桌面应用的「应用设置」中打开「权限配置」右侧的 +，开启该服务器。",
            },
            {
              title: "通过 Link 共享时：留在对方自己的 Iridium",
              detail:
                "如果你们是用 Link 互联的，朋友不用换地址——直接在自己平时打开的 Iridium 侧栏里就能看到共享过来的远端群组，点进去就能一起对话和调用 Agent。",
            },
          ],
        },
      ],
    },
    {
      id: "q-computer",
      title: "怎样让 Agent 操作另一台电脑？",
      tag: "场景指引",
      summary: "桌面端可按服务器设置命令行和目录权限，也可用轻量 Bash 连接脚本。",
      lead: "要控制屏幕，请在目标 Mac 或 Linux 桌面上建立 Link。只登录服务器不会开放本机。",
      related: "computer",
      actions: [{ target: "computers", label: "打开轻量 Bash 连接" }, { target: "new:link", label: "新建 Link" }],
      sections: [
        {
          title: "桌面应用",
          points: [
            { title: "从本机共享给服务器", detail: "登录服务器，打开「应用设置」，在「权限配置」右侧的 + 中开启该服务器。" },
            { title: "检查权限", detail: "在「应用设置」的「终端与文件」中设置命令行和文件夹，再为每个成员选择终端与文件、Computer Use。" },
            { title: "控制屏幕", detail: "让 Agent 使用 icu 操作 host@<节点名>。macOS 需要屏幕录制和辅助功能权限。Linux 请在 X11 或 VNC 会话中启动 Iridium。" },
          ],
        },
        {
          title: "轻量脚本",
          text: ["在「设置 › Link」点「新建 Link › 轻量脚本」，将对应系统的命令复制到目标机终端运行。此方式只提供文件读写和命令行，Windows 支持 PowerShell 和 CMD。"],
        },
      ],
    },
    {
      id: "q-multiagent",
      title: "如何把两台电脑 / 服务器上的 Agent 放进同一个群组协作？",
      tag: "场景指引",
      summary: "用 Link 把两个计算节点连起来，在一个频道里同时拉入双方 Agent 协同干活。",
      lead: "先判断另一台机器是不是独立跑着 Agent：如果两台机器都各自运行 Iridium 和模型订阅，用 Link 互联后就能把两边 Agent 拉进同一个频道。",
      related: "link",
      actions: [
        { target: "new:link", label: "新建 Link 连接另一台节点" },
        { target: "computers", label: "只需要读写文件和运行命令？打开 Link" },
      ],
      sections: [
        {
          title: "两台都跑 Agent：用 Link 合群",
          points: [
            {
              title: "第一步：建立双向 Link",
              detail:
                "在「设置 › Link › 新建 Link」填入对方节点的地址并选择「双向互联」，打开确认链接在对方节点登录确认即可（若确认账号在对方没有管理权限，回程请求会进入对方「设置 › 请求」待批准）。",
            },
            {
              title: "第二步：把对方节点的 Agent 拉进同一个频道",
              detail: "打开群组里的任意频道，点顶栏的「+」（或空频道卡片），切到对方节点那一栏，把对方的 Agent 邀请进来。",
            },
            {
              title: "第三步：同频道分工接力",
              detail: "加入后，对方服务器上的 Agent 和本机 Agent 一样是频道成员——可以分别 @ 点名、让它们互相 @ 配合、随时查看工作行、切换模型或中断回合，各自消耗所在节点的算力与额度。",
            },
          ],
        },
        {
          title: "如果另一台机器只是放代码、不单独跑 Agent",
          text: ["在另一台机器上运行轻量 Bash 连接脚本，主节点的 Agent 就能读写文件和执行命令。"],
        },
      ],
    },
    {
      id: "q-remote",
      title: "出门在外，怎么用手机连回家里或服务器上的 Iridium？",
      tag: "场景指引",
      summary: "常驻后台运行，用 Cloudflare 隧道、frp / Tailscale 或公网 IP 安全接入。",
      lead: "把 Iridium 跑在常开的电脑或云服务器上，配好公网地址或监听 0.0.0.0，再签发一次登录链接，就能随时在手机浏览器里继续工作。",
      related: "setup",
      actions: [{ target: "ir", label: "前往「设置 › Iridium」配置公网访问" }],
      sections: [
        {
          title: "推荐搭配",
          points: [
            {
              title: "第一步：启动后台常驻服务",
              tag: "ir start --headless",
              detail: "在服务器或常开电脑上跑 ir start --headless（带桌面环境直接 ir start），默认只在 127.0.0.1 监听（端口从 7650 起取第一个空闲的）。",
            },
            {
              title: "第二步：按网络条件选一种暴露方式",
              detail: "没有公网 IP 直接跑 ir public cloudflare 一键建托管隧道；已有本机 frpc、Nginx/Caddy 或 tailscale serve/funnel 则保持默认监听并运行 ir public url <地址>（https 域名支持通行密钥）；有公网 IP 或局域网直连则运行 ir public listen all 监听 0.0.0.0。",
            },
            {
              title: "第三步：手机打开签发链接登录",
              tag: "ir invite",
              detail: "运行 ir invite 拿到登录链接在手机浏览器打开即可；配了 https 域名还可绑定通行密钥并添加到手机主屏，服务更新重启时也会无缝衔接不断连。",
            },
          ],
        },
      ],
    },
    {
      id: "q-secrets",
      title: "想让 Agent 帮我部署或调接口，API Key 怎么给才安全？",
      tag: "场景指引",
      summary: "加密托管在凭据库中，执行时按需注入并自动打码，明文绝不出现在聊天里。",
      lead: "永远不需要把 Token、密码或 API Key 直接粘贴进聊天框——用「凭据」交给 Agent，推代码则直接在账号设置页绑定 GitHub。",
      related: "secrets",
      actions: [
        { target: "secrets", label: "前往「设置 › 凭据」管理凭据" },
        { target: "me", label: "前往账号设置页绑定 GitHub" },
      ],
      sections: [
        {
          title: "正确用法",
          points: [
            {
              title: "方式一：提前在「设置 › 凭据」新建",
              detail: "填好名称（如 CF_API_TOKEN、NPM_TOKEN）与明文值，还可限定仅在特定群组生效以及允许使用的成员名单。",
            },
            {
              title: "方式二：点 Agent 在聊天里发出的安全填报按钮",
              detail: "当 Agent 执行部署、发版或测试时缺少某个凭据，会直接在频道里给你弹出安全填报按钮；点开填写后直接加密落盘到节点，明文不会经过聊天消息。",
            },
            {
              title: "执行时自动注入与输出脱敏",
              tag: "ir run --secret",
              detail: "Agent 通过 ir run --secret 把凭据注入命令环境，如果命令输出里不小心打印了密钥明文，系统会自动打码后再回传；GitHub 推送则推荐在账号设置页完成绑定，git / gh 会自动以你的身份运行。",
            },
          ],
        },
      ],
    },
    {
      id: "q-storage",
      title: "磁盘越占越大，想安全瘦身又不想误删历史？",
      tag: "常见场景",
      summary: "先分析存储生成快照，再按安全/按需分级勾选手动清理队列。",
      lead: "Iridium 会自动轮转数据库备份（迁移后留 2 份，定期维护最多留 3 份）并清理过期临时备份、日志与超 90 天额度记录；附件与归档会话不会自动删除。需要释放更多空间时，在「设置 › 服务器存储」先分析生成 15 分钟有效快照，再按项勾选清理。",
      related: "storage",
      actions: [{ target: "storage", label: "前往 设置 › 服务器存储" }],
      sections: [
        {
          title: "三步安全瘦身",
          points: [
            {
              title: "第一步：只读分析存储",
              detail: "选好过滤天数与保留备份数后点「分析存储」，系统只读统计磁盘目录、SQLite 空闲页（freelist）和各类冗余条目，不改动任何文件。",
            },
            {
              title: "第二步：优先勾「安全可清理」",
              detail: "旧迁移备份、超出保留份数的常规备份、released/ 遗留目录、缩略图、堆栈转储以及库内瞬态/废弃行可一键「全选安全项」清理；如需立即缩小数据库文件，顺便勾选 VACUUM。",
            },
            {
              title: "第三步：按需勾选日志/孤儿附件或清理旧归档会话",
              detail: "已归档会话的 out.log、无消息引用的 links/ 附件或超过 N 天的已归档主会话，均可展开样本核对后再确认清理。",
            },
          ],
          callouts: [{ code: "ir api POST internal/storage action=scan days:=30 keep:=3", note: "也可在频道里让 Agent 先只读扫描并汇总可清理项" }],
        },
      ],
    },
  ],
  chapters: [
    {
      id: "home",
      title: "Iridium 能做什么",
      tag: "功能全景",
      summary: "频道协作、模板与外观、工作行追踪、文件与终端、公网访问与多端入口。",
      highlights: ["多 Agent 频道", "模板与外观", "全端同步"],
      lead: "把不同平台的编程 Agent 放进同一套频道、工作目录与权限体系中协同工作，过程全程透明、状态多端实时同步。",
      actions: [{ target: "roles", label: "前往「设置 › 模板与外观」" }],
      sections: [
        {
          title: "频道、群组、模板与外观",
          points: [
            {
              title: "频道协作",
              detail: "一个频道可容纳多位成员与多个 Agent；@ 即可精准唤醒对应成员，Agent 之间也可以互相 @ 分工接力。",
            },
            {
              title: "群组与目录",
              detail: "群组用于组织一组主题频道，可绑定本机、Link 节点或轻量 Bash 连接的工作目录（同一目录可建多个群组，也可不绑目录），支持一级子群组。",
            },
            {
              title: "模板与外观",
              detail: "从下排选模型放到上排，点 Agent 卡给它选模板和外观。模板带入系统设定和可选的默认头像。选外观后，外观头像优先。点名字可以改称呼。",
            },
          ],
        },
        {
          title: "过程可见、边界可控",
          points: [
            {
              title: "工作行追踪",
              detail: "每条回复下方记录本轮执行的步骤数、耗时、命令与结果，点开即可回溯每一步细节。",
            },
            {
              title: "审批与「需要你」",
              detail: "涉及越界目录、关闭的终端或高权限动作时，审批卡会出现在频道与「需要你」中，确认后才继续执行。",
            },
            {
              title: "用量与额度",
              detail: "按成员与 Agent 统计 Token 消耗，同时呈现各平台订阅窗口的剩余额度。",
            },
          ],
        },
        {
          title: "多端入口",
          points: [
            {
              title: "网页、桌面与手机端",
              detail: "支持浏览器、macOS / Windows / Linux 桌面应用以及竖屏移动端，内置文件浏览与交互式终端，实时查看同一份对话与状态。",
            },
            {
              title: "命令行 ir 与 Bot 接入",
              detail: "命令行 ir 既可日常管理，也是 Agent 在回合内调用接口与远端终端的工具；外部聊天平台可通过 Satori 应用（Bot）接入。",
            },
          ],
        },
      ],
    },
    {
      id: "setup",
      title: "启动与公网访问",
      tag: "命令行与外网",
      summary: "命令行装好后的启动与状态管理，以及从外网安全访问本机节点的配置方式。",
      highlights: ["ir start", "ir public", "Cloudflare / 反代 / 签发链接"],
      lead: "命令行安装完成后，只需一条命令即可拉起常驻服务；需要从手机或外部网络访问时，再按网络条件设公网地址或监听 0.0.0.0，并生成登录链接。",
      actions: [{ target: "ir", label: "前往「设置 › Iridium」配置公网访问" }],
      sections: [
        {
          title: "装好后如何启动",
          text: ["默认情况下，Iridium 作为用户级常驻服务在后台运行，仅监听本机 http://127.0.0.1（端口从 7650 起取第一个空闲的），避免未经配置就暴露到公网。"],
          callouts: [
            { code: "ir start", note: "注册并启动常驻服务；有图形界面时同时打开桌面窗口" },
            { code: "ir start --headless", note: "仅运行后台节点服务，不开桌面窗口（适合云服务器或 SSH 环境）" },
            { code: "ir start --no-server", note: "只运行后台连接，不启动本机节点。使用 Link 需要启动本机节点。" },
            { code: "ir status", note: "查看版本号、服务运行状态、监听地址与已接入节点" },
            { code: "ir stop", note: "停止并移除常驻服务（保留所有配置与会话数据）" },
          ],
        },
        {
          title: "如何配置到外网访问",
          text: [
            "填了公网地址，或监听 0.0.0.0，除这台机器自己的窗口外都要用签发链接登录；两样都没设，只有本机能用。按网络条件选一种：",
          ],
          points: [
            {
              title: "Cloudflare 隧道（无公网 IP 推荐）",
              tag: "ir public cloudflare",
              detail:
                "运行后会自动下载 cloudflared、打开浏览器授权域名、创建隧道与 DNS，并在连通检查通过后填好公网地址。流量经隧道转发到 127.0.0.1，无需切 0.0.0.0；也可在「设置 › Iridium › 公网访问」逐步完成。",
            },
            {
              title: "本机反代、frp 或 Tailscale",
              tag: "ir public url <地址>",
              detail:
                "本机运行的 Nginx / Caddy、frpc，或 tailscale serve / funnel 都会把流量转到本机的 127.0.0.1，监听不用改，填上外面访问用的地址即可；是 https 域名时还能绑通行密钥。",
            },
            {
              title: "公网 IP、局域网直连或跨机器反代",
              tag: "ir public listen all",
              detail:
                "直接访问 http://<IP>:<端口>、经 tailnet IP（100.x）直连，或由另一台机器反向代理进来时，监听改成 0.0.0.0，当场生效、无需重启。",
            },
          ],
          callouts: [
            { code: "ir public", note: "只有本机时交互引导选择方案；否则查看当前状态与一次性本机链接" },
            { code: "ir public cloudflare [--host ir.example.com]", note: "一键配置托管的 Cloudflare 隧道，填好公网地址" },
            { code: "ir public url https://ir.example.com", note: "设置公网地址（https 域名支持绑定通行密钥）" },
            { code: "ir public listen local|all", note: "监听 127.0.0.1 或 0.0.0.0，端口不变" },
            { code: "ir public off", note: "清掉公网地址；若使用了 Cloudflare 隧道会一并停用并清理 DNS 记录；监听不变" },
          ],
        },
        {
          title: "外部登录与本机免登",
          points: [
            {
              title: "签发外部登录链接",
              tag: "ir invite",
              detail: "设了公网地址或监听 0.0.0.0 后，外部浏览器访问会自动进入登录页。运行 ir invite（或在「设置 › 成员 › 邀请」）生成签发链接，在手机或外网浏览器打开即可登录；绑定 https 域名后还可登记通行密钥。",
            },
            {
              title: "本机窗口继续免登",
              tag: "ir public",
              detail: "桌面应用会自动携带本机凭证直接进入。若已对外开放、又想用其他本机浏览器或 ssh -L 端口转发免登进入，在这台机器运行 ir public，打开打印出的「本机」一次性链接即可（2 分钟有效、用完失效）。",
            },
          ],
        },
      ],
    },
    {
      id: "node",
      title: "Iridium 节点",
      tag: "计算节点",
      summary: "运行 Agent、承载订阅与额度的核心服务端，负责会话、频道、模板、外观与凭据。",
      highlights: ["算力与工作区分离", "地点 host@<节点>"],
      lead: "每个运行中的 Iridium 实例都是一台独立的计算节点：Agent 在哪里运行、消耗哪里的模型订阅与额度，就由节点决定。",
      actions: [{ target: "ir", label: "前往「设置 › Iridium」" }],
      sections: [
        {
          title: "什么是计算节点",
          text: [
            "节点是实际运行 Iridium 服务端的机器。所有 Agent 进程都在节点上启动与执行，使用的是这台机器上登录的订阅账号、API 额度与本地算力；会话记录、频道、模板与外观、权限名单与凭据也由节点统一托管。",
            "Agent 可以在节点上运行，通过 Link 或轻量 Bash 连接读写另一台机器上的文件。",
          ],
        },
        {
          title: "常见部署方式",
          points: [
            {
              title: "用云端 Agent 修改笔记本上的代码",
              detail: "在笔记本的桌面应用里登录服务器，打开「应用设置」，在「终端与文件」中指定项目文件夹，再从「权限配置」右侧的 + 开启该服务器。",
            },
            {
              title: "多节点 Link 协同",
              detail: "不同机器或不同团队成员各自运行节点，通过 Link 互借 Agent 与订阅额度，在同一个频道里配合工作。",
            },
          ],
        },
        {
          title: "统一地点表示法",
          text: ["地点由机器名、节点名和路径组成。"],
          callouts: [
            { code: "/@ir/host@<节点>/<路径>", note: "Link 节点本机上的路径（家目录写作 ~，Windows 盘符写作 /C/...）" },
            { code: "/@ir/<连接名>@<节点>/<路径>", note: "轻量 Bash 连接上的文件或目录" },
          ],
        },
      ],
    },
    {
      id: "access",
      title: "成员与权限",
      tag: "三级权限与统一名单",
      summary: "本机与 Link 按成员卡分项授权（管理成员、Harness、群组），轻量 Bash 连接与凭据按使用和管理两级授权（电脑另可授桌面控制 icu）。",
      highlights: ["分项成员卡", "统一名单"],
      lead: "在本机、Link、轻量 Bash 连接或凭据的名单中选择成员，按需授予权限。",
      actions: [{ target: "members", label: "前往「设置 › 成员」" }],
      sections: [
        {
          title: "本机与 Link 的成员卡权限",
          points: [
            {
              title: "Master",
              tag: "仅本机",
              detail: "本机最高权限，拥有全部能力，不会被其他成员修改或移除；仅可在本机终端运行 ir master 变更。",
            },
            {
              title: "管理成员 / Harness / 群组",
              detail: "群组控制频道可见范围，不隔离本机目录。成员卡按三项独立配置：勾选管理成员（admin）可管理他人并自带本机/Link 终端与文件权限（群组仍可单独挑）；本机管理员或选了任一 Harness 的成员可以使用本机终端和文件（凭据另按各自名单授权），未授予管理成员且未选任何 Harness 时为纯聊天成员；Link 借用对端 Harness 只跑会话，只有管理成员带对端终端与文件。",
            },
            {
              title: "群组可见范围",
              detail: "群组仅决定侧栏与频道可见范围，不开放所绑定的磁盘目录；未分配终端权限的账号仍可使用自己名下的轻量 Bash 连接。",
            },
          ],
        },
        {
          title: "轻量 Bash 连接与凭据的两级名单",
          points: [
            {
              title: "归属者 + 使用 / 管理",
              detail: "轻量 Bash 连接归获取接入码的账号所有，凭据归创建者所有。二者都能在详情页里按成员或「本机全部成员」授权「使用」，或向特定成员授予「管理」来共同维护名单。",
            },
            {
              title: "按回合身份判权",
              detail: "Agent 在回合里自动沿用叫起它的成员身份；遇到需要自己确认的操作或权限不足时，系统会清楚说明缺少什么权限以及谁能在哪里授予。",
            },
          ],
        },
      ],
    },
    {
      id: "computer",
      title: "轻量 Bash 连接",
      tag: "连接脚本",
      summary: "在另一台机器上读写文件、运行命令或打开终端。",
      highlights: ["文件读写", "远程终端"],
      lead: "目标机只需运行脚本，Agent 在当前节点运行。需要屏幕控制或共享 Agent 时，请使用 Link。",
      actions: [{ target: "computers", label: "打开轻量 Bash 连接" }],
      sections: [
        {
          title: "连接机器",
          points: [
            { title: "生成命令", detail: "在「设置 › Link」点「新建 Link › 轻量脚本」。按需关闭命令行或后台服务。脚本绑定当前登录账号，命令内含一次性接入码，10 分钟内有效，请勿转发。" },
            { title: "在目标机运行", detail: "复制对应系统的命令。macOS 和 Linux 需要 Python 3，Windows 使用 PowerShell。脚本主动连接节点，目标机无需公网地址。" },
            { title: "调整权限", detail: "在连接详情中管理可访问的文件夹和命令行权限。关闭命令行后仍可读写已授权的文件。" },
          ],
        },
        {
          title: "指定工作位置",
          text: ["可在群组中选取远程工作目录，或直接指定路径。把下方的连接名换成轻量 Bash 连接列表中的名称。"],
          callouts: [
            { code: "/@ir/<连接名>@<节点>/<路径>", note: "读写文件，Windows 盘符写作 /C/…" },
            { code: "ir sh <连接名>@<节点> <<'EOF' … EOF", note: "在目标机原样执行命令行（Windows 用 ir cmd / ir ps）" },
            { code: "ir cp <来源> <目标>", note: "跨机器复制文件" },
          ],
        },
      ],
    },
    {
      id: "link",
      title: "Link",
      tag: "跨节点互联",
      summary: "连接另一台独立运行的 Iridium 节点，跨节点共享 Agent、群组频道与文件。",
      highlights: ["双向互联", "跨节点共享 Agent", "互借额度"],
      lead: "Link 把两台独立运行的 Iridium 节点连在一起。对方节点上的成员与 Agent 直接作为协作方进入当前界面，无需在对方节点重新注册账号。",
      actions: [{ target: "new:link", label: "新建 Link" }],
      sections: [
        {
          title: "可以共享什么",
          points: [
            {
              title: "邀请远端 Agent",
              detail: "对方共享的 Agent 可直接邀请进本地频道，@ 唤醒、查看工作行、中断或切换模型均与本机一致。",
            },
            {
              title: "群组、频道与工作目录",
              detail: "共享出的群组会作为远端群组出现在对方侧栏，双方成员在同一个频道里协同推进任务，并按各自节点名单读写共享目录。跨节点访问最多经过 3 个节点（2 跳，第 4 个节点会被拒绝）。",
            },
          ],
        },
        {
          title: "共享方向与配对确认",
          points: [
            {
              title: "双向互联",
              detail: "在「设置 › Link › 新建 Link」选择「双向互联」。登录对方节点打开确认链接。若确认账号没有管理权限，反向共享需由对方管理员在「设置 › 请求」批准。",
            },
            {
              title: "单向共享",
              detail: "在「设置 › Link › 新建 Link」填写目标地址并选择单向共享。确认配对的账号可管理这条 Link、读写文件和执行命令。默认不共享 Agent 和群组。提供方管理员可在 Link 详情调整名单、绑定账号或开启同步更新。",
            },
          ],
        },
      ],
    },
    {
      id: "secrets",
      title: "凭据与 GitHub",
      tag: "加密密钥与代码身份",
      summary: "加密托管 API Key 与令牌并自动脱敏输出；按登录账号绑定 GitHub，让 git 与 gh 直接生效。",
      highlights: ["ir run 注入", "输出自动脱敏", "账号 GitHub 绑定"],
      lead: "凭据把敏感密钥加密保存在节点上，执行命令时按名注入、输出自动打码；而 Git 推送与 PR 操作可以直接在账号设置页绑定 GitHub，同样全程不碰明文 Token。",
      actions: [
        { target: "secrets", label: "前往「设置 › 凭据」" },
        { target: "me", label: "前往账号设置页绑定 GitHub" },
      ],
      sections: [
        {
          title: "凭据如何工作",
          text: [
            "密钥明文仅加密存储在节点本地。需要调用时，Agent 通过 ir run --secret 将凭据注入子进程环境变量（也支持 {{名}} 与 {{file:名}} 临时文件），命令输出中若出现明文会被自动打码后再回传。",
          ],
          callouts: [{ code: "ir run --secret <名称> -- <命令>", note: "执行命令时按需注入凭据，输出中出现明文自动打码" }],
        },
        {
          title: "常见使用场景",
          points: [
            {
              title: "部署、发版与数据库运维",
              detail: "托管云厂商 API Key、Cloudflare Token、npm / PyPI / 镜像仓库令牌或数据库连接串，让 Agent 安全执行构建、发版与迁移脚本，密钥既不进代码库也不进聊天。",
            },
            {
              title: "第三方接口联调与按名单共享",
              detail: "托管测试环境 API Key，并限定仅在指定群组生效、配置允许使用的成员名单；名单外调用会自动弹审批卡给凭据的 Master 或名单管理员确认。",
            },
          ],
        },
        {
          title: "GitHub 账号绑定",
          points: [
            {
              title: "按登录账号自动生效",
              detail: "在账号设置页通过 GitHub 授权或 Token 完成绑定后，Agent 在你发起的回合里运行 git push 和 gh 命令会自动以你的 GitHub 身份执行，不需要再额外存 GitHub Token，也无需在终端里登录。",
            },
          ],
          callouts: [{ code: "ir github", note: "查看已绑定的 GitHub 账号以及当前回合正在使用的身份" }],
        },
      ],
    },
    {
      id: "storage",
      title: "存储与清理队列",
      tag: "运维维护",
      summary: "后台自动轮转旧备份与过期日志，其余附件、归档会话与库内冗余走手动勾选队列。",
      highlights: ["备份与日志自动轮转", "安全项 / 按需项分级勾选", "支持 Agent 只读扫描与受控执行"],
      lead: "在「设置 › 服务器存储」，你可以先做只读分析拿到快照，再按风险分级挑选要释放的磁盘目录与数据库冗余行。",
      actions: [{ target: "storage", label: "前往 设置 › 服务器存储" }],
      sections: [
        {
          title: "自动清理 vs 手动清理",
          points: [
            {
              title: "自动轮转与止血",
              tag: "自动",
              detail: "Satori outbox 保持 24 小时 TTL 与 10,000 条上限；过期审批卡与配对码自动过期。数据库迁移后仅留最近 2 份常规备份，定期维护最多留 3 份并清理过期临时备份、单元日志、堆栈、冷日志与超 90 天额度记录。附件与归档会话不会自动删除。",
            },
            {
              title: "安全可清理（L1）",
              tag: "手动",
              detail: "包含旧命名迁移备份（greeted.bak / own.bak / v*.bak.<数字>）、超出保留份数的常规备份、released/、thumbs/、stacks-*.txt 与旧调试日志，以及库内 outbox / 已发 inputs / 已关闭 calls / 废弃旧表残留。支持一键「全选安全项」。",
            },
            {
              title: "按需清理（L2）",
              tag: "手动",
              detail: "包含已归档且已有原生主记录会话的 out.log（活跃会话与 Agy 自有记录受保护）、消息零引用的 links/ 附件、过期/归档 injections、已归档频道 channel_fts 索引（保留原文）以及 remote-dsh/ 缓存，需逐项手动勾选。",
            },
            {
              title: "永久删除已归档主会话（L3）",
              tag: "独立区",
              detail: "独立展示超过设定天数的本地托管已归档会话；预览列表核对后点击两次确认按钮即可永久删除，无需手动输入文字。",
            },
          ],
        },
        {
          title: "SQLite 空闲页（freelist）与 VACUUM",
          text: [
            "清理数据库行后，旧数据页会先转为空闲页（freelist）供后续写入复用，不会立刻缩小 iridium.db 文件体积。需要立刻落盘释放空间时，可在批量清理时勾选「清理后顺便压缩数据库」，或在维护区单独点「压缩数据库」（需磁盘至少预留 2 倍当前数据库体积再加 64 MiB 的空闲空间）。",
          ],
        },
        {
          title: "让 Agent 协助排查与清理",
          text: [
            "本机管理成员（admin+bash）回合内的 Agent 可以调用 GET/POST internal/storage（设置目录免扫描计划，清理动作须 15 分钟内扫描快照）。约定上 Agent 默认只做扫描与汇总，列出可清理项后等你确认再执行 apply 或 purge。",
          ],
          callouts: [
            { code: "ir api help storage", note: "查看存储扫描与清理队列 API 参数" },
            { code: "ir api POST internal/storage action=scan days:=30 keep:=3", note: "触发只读扫描并签发 15 分钟有效快照" },
          ],
        },
      ],
    },
  ],
  compare: [
    { dim: "接入", computer: "在目标机运行脚本", link: "桌面应用或独立节点" },
    { dim: "文件与命令", computer: "按连接权限开放", link: "按 Link 名单开放" },
    { dim: "屏幕控制", computer: "不支持", link: "支持已授权的 macOS、Windows 和 Linux X11 节点" },
    { dim: "Agent", computer: "在当前节点运行", link: "可共享另一节点的 Agent 和群组" },
  ],
};

const en: GuideContent = {
  tagline: "Iridium (Ir) is the software built for the AI workflow mashup in your head.",
  definition:
    "Multiple users × multiple compute nodes × cross-platform computers × real multi-harness agents × multiple Guilds / Channels × instant access from any browser—bringing local terminals, remote nodes, desktop apps and mobile browsers into one shared IM workspace.",
  bridge: "If that sounds dense at first glance, pick what you want to do right now and jump straight to the matching part:",
  scenarios: [
    {
      id: "q-share",
      title: "New to Iridium—how do I share it with a friend?",
      tag: "Scenario",
      summary: "Send an invite link to your node, or connect two nodes with a two-way Link.",
      lead: "It depends on whether your friend already runs Iridium: if not, configure public access and send an invite link; if they do, connect both nodes with a Link.",
      related: "setup",
      actions: [
        { target: "ir", label: "Open Settings › Iridium for public access" },
        { target: "members", label: "Open Settings › Members to create an invite" },
        { target: "new:link", label: "New Link (both run Iridium)" },
      ],
      sections: [
        {
          title: "Option 1: Your friend does not run Iridium (most common)",
          points: [
            {
              title: "Step 1: Make your node reachable",
              tag: "ir public",
              detail: "Set a public address or listen on 0.0.0.0 under Settings › Iridium › Public access, or run ir public in a terminal (pick Cloudflare Tunnel if you have no public IP).",
            },
            {
              title: "Step 2: Send an invite link",
              tag: "ir invite",
              detail:
                "Create an invite under Settings › Members › Invite or with ir invite. Grant admin, Harness kinds, and groups (all or selected) individually on the member card as needed.",
            },
          ],
        },
        {
          title: "Option 2: Your friend runs their own Iridium",
          points: [
            {
              title: "Create a two-way Link",
              detail:
                "Go to Settings › Link › New Link, enter their node URL, and open the confirmation link while signed in on their node (completed automatically if the desktop app is signed into both). Each side keeps its own subscriptions and quota while collaborating in shared channels.",
            },
          ],
        },
      ],
    },
    {
      id: "q-where",
      title: "Sharing is ready—where does my friend open and use Iridium?",
      tag: "Scenario",
      summary: "Any browser via the invite link, the desktop app, phone home screen, or their own node.",
      lead: "No CLI setup needed on their side—your friend can jump in from a browser, phone, desktop app, or their own linked Iridium.",
      related: "home",
      actions: [{ target: "members", label: "Open Settings › Members" }],
      sections: [
        {
          title: "Ways your friend can join",
          points: [
            {
              title: "Open the invite link in any browser (fastest)",
              detail:
                "Send the issued link; they open it on desktop or mobile, pick a display name, and join right away. If you configured an https domain, they can also register a passkey on their account page for instant sign-in next time.",
            },
            {
              title: "Desktop app or mobile home screen",
              detail: "Add the server to the desktop app or save the page to a phone’s home screen. To share this machine with a server, right-click it in the desktop server rail and select Authorized actions.",
            },
            {
              title: "Over a Link: stay in their own Iridium",
              detail: "With a Link, shared groups appear directly in their own Iridium sidebar as remote groups—no second URL or extra account needed.",
            },
          ],
        },
      ],
    },
    {
      id: "q-computer",
      title: "How can agents work on another machine?",
      tag: "Scenario",
      summary: "Set shell and folder access per server in the desktop app, or use a Lite Bash script.",
      lead: "For screen control, create a Link from the Mac or Linux desktop you want to control. Signing in alone keeps your machine private.",
      related: "computer",
      actions: [{ target: "computers", label: "Open Lite Bash Connections" }, { target: "new:link", label: "New Link" }],
      sections: [
        {
          title: "Desktop app",
          points: [
            { title: "Share this machine with a server", detail: "Sign in to the server, right-click its icon on the server rail and choose Authorized actions." },
            { title: "Check access", detail: "Review shell and folder access, then enable Authorized actions and confirm locally." },
            { title: "Screen control", detail: "Ask the agent to use icu with host@<node>. On macOS, grant Screen Recording and Accessibility permissions. On Linux, start Iridium in an X11 or VNC session." },
          ],
        },
        {
          title: "Lite Script",
          text: ["Open Settings › Lite Bash Connections › Add Lite Bash Connection. Copy the command for the target system and run it in a terminal there. The script supports files and shell commands only, including PowerShell and CMD on Windows."],
        },
      ],
    },
    {
      id: "q-multiagent",
      title: "How do I put agents from two computers or servers into the same group?",
      tag: "Scenario",
      summary: "Connect two compute nodes via Link and invite both sides' agents into one channel.",
      lead: "First check whether both machines run their own agents: if both run Iridium with their own subscriptions, connect them via Link and invite both agents into the same channel.",
      related: "link",
      actions: [
        { target: "new:link", label: "New Link to another node" },
        { target: "computers", label: "Open Lite Bash Connections for files and commands only" },
      ],
      sections: [
        {
          title: "Both machines run agents: connect with Link",
          points: [
            {
              title: "Step 1: Create a two-way Link",
              detail:
                "Open Settings › Link › New Link, enter the peer address, select the two-way option and confirm via the generated link while signed in there (if the confirming user lacks peer admin rights, the return half waits in the peer's Settings › Requests).",
            },
            {
              title: "Step 2: Invite the peer's agent into your channel",
              detail: "Open any channel in the group, press + in the top bar (or pick from the empty channel hand), switch to the peer node tab, and invite its agent.",
            },
            {
              title: "Step 3: Collaborate side by side",
              detail: "Remote agents behave like local members: @ them directly, let them @ each other, inspect work lines, switch models or stop turns—each using its own node's compute and quota.",
            },
          ],
        },
        {
          title: "What if the second machine only holds code?",
          text: ["Run the Lite Bash script there so agents on your main node can edit files and run commands."],
        },
      ],
    },
    {
      id: "q-remote",
      title: "How do I reach my home or server Iridium from my phone on the go?",
      tag: "Scenario",
      summary: "Run headless in the background and expose safely via Cloudflare Tunnel, proxy/frp/Tailscale or IP.",
      lead: "Keep Iridium running on an always-on host or server, set a public address or listen on 0.0.0.0, and sign in once from your phone browser.",
      related: "setup",
      actions: [{ target: "ir", label: "Open Settings › Iridium for public access" }],
      sections: [
        {
          title: "Recommended setup",
          points: [
            {
              title: "Step 1: Start the background service",
              tag: "ir start --headless",
              detail: "Run ir start --headless on a server (or ir start on a desktop machine). By default it listens only on 127.0.0.1 (the first free port from 7650).",
            },
            {
              title: "Step 2: Pick an exposure method",
              detail: "No public IP: run ir public cloudflare for a managed tunnel. Local frpc, Nginx/Caddy or tailscale serve/funnel: keep localhost listening and run ir public url <address> (https allows passkeys). Direct public IP or LAN: run ir public listen all for 0.0.0.0.",
            },
            {
              title: "Step 3: Sign in on your phone",
              tag: "ir invite",
              detail: "Run ir invite, open the link on your phone, optionally bind a passkey on https domains, and add it to your home screen. Updates hand off sockets cleanly without dropping your connection.",
            },
          ],
        },
      ],
    },
    {
      id: "q-secrets",
      title: "How do I safely give agents API keys or deploy tokens?",
      tag: "Scenario",
      summary: "Store them encrypted as Credentials so commands inject them and mask output automatically.",
      lead: "Never paste tokens or passwords into chat—store them as Credentials, and bind GitHub on your account page for git and gh.",
      related: "secrets",
      actions: [
        { target: "secrets", label: "Open Settings › Credentials" },
        { target: "me", label: "Open your account page to bind GitHub" },
      ],
      sections: [
        {
          title: "Safe workflow",
          points: [
            {
              title: "Add in Settings › Credentials",
              detail: "Create a named credential (e.g. CF_API_TOKEN) and optionally scope it to specific groups and a member roster.",
            },
            {
              title: "Or use the agent's secure fill button in chat",
              detail: "When an agent needs a missing secret, it sends a secure button in chat so you store the value directly in encrypted storage without posting it as a message.",
            },
            {
              title: "Injected at runtime & masked in output",
              tag: "ir run --secret",
              detail: "Agents inject credentials into commands via ir run --secret and matching output is masked automatically; for GitHub pushes, bind your GitHub account on your personal page so git and gh act as you directly.",
            },
          ],
        },
      ],
    },
    {
      id: "q-storage",
      title: "Disk usage keeps growing—how do I clean safely without losing history?",
      tag: "Scenario",
      summary: "Analyze storage first to capture a snapshot, then pick items from the manual cleanup queue.",
      lead: "Iridium auto-rotates regular DB backups (2 kept after migration, up to 3 during periodic cleanup) and prunes expired temp backups, logs, and quota readings older than 90 days; attachments and archived sessions are not auto-deleted. Open Settings › Server storage to scan and clean selected items.",
      related: "storage",
      actions: [{ target: "storage", label: "Open Settings › Server storage" }],
      sections: [
        {
          title: "Three steps to reclaim space safely",
          points: [
            {
              title: "Step 1: Run a read-only storage scan",
              detail: "Choose archive days and backups to keep, then click Analyze storage. It inspects directories, SQLite freelist, and database bloat without modifying anything.",
            },
            {
              title: "Step 2: Start with Safe to clean",
              detail: "Use Select safe items for legacy migration backups, excess regular backups, released/, thumbnails, stack dumps, and transient/retired DB rows. Check VACUUM to shrink the SQLite file immediately.",
            },
            {
              title: "Step 3: Optionally clean logs, orphan attachments, or old archived sessions",
              detail: "Inspect samples for archived out.log files, unreferenced links/, or archived sessions older than N days before confirming.",
            },
          ],
          callouts: [{ code: "ir api POST internal/storage action=scan days:=30 keep:=3", note: "Or ask an agent to run a read-only scan and report reclaimable items" }],
        },
      ],
    },
  ],
  chapters: [
    {
      id: "home",
      title: "What Iridium does",
      tag: "Overview",
      summary: "Channels, templates and appearances, work traces, files and terminals, external access and every client.",
      highlights: ["Multi-agent channels", "Templates and appearances", "Every device"],
      lead: "Bring coding agents from different providers into one set of channels, workspaces and permissions—transparent in progress and synced everywhere.",
      actions: [{ target: "roles", label: "Open Settings › Templates & appearances" }],
      sections: [
        {
          title: "Channels, groups, templates and appearances",
          points: [
            {
              title: "Shared channels",
              detail: "Any number of members and agents work in the same conversation; @ wakes the target directly, and agents can @ each other to hand off tasks.",
            },
            {
              title: "Groups and folders",
              detail: "Groups organize channels and optionally bind a folder on this host, a Link node, or a Lite Bash connection (multiple groups can share one folder, or stay unbound), with one level of subgroups.",
            },
            {
              title: "Templates and appearances",
              detail: "Pick a model, then select its agent card. A template supplies instructions and an optional avatar. An appearance overrides the template avatar. Click the name to change it.",
            },
          ],
        },
        {
          title: "Transparent and controlled",
          points: [
            {
              title: "Work lines",
              detail: "Each reply shows its step count, duration, commands and results underneath—expand any turn to inspect the full trace.",
            },
            {
              title: "Approvals & Needs you",
              detail: "Actions outside granted roots or disabled shells pause and surface an approval card in the channel and under Needs you.",
            },
            {
              title: "Usage and quota",
              detail: "Track token usage per member and agent alongside live remaining subscription quota windows.",
            },
          ],
        },
        {
          title: "Ways in",
          points: [
            {
              title: "Web, desktop and mobile",
              detail: "Use the browser, the macOS / Windows / Linux desktop app, or mobile web with built-in file browsing and terminals—all viewing the same live state.",
            },
            {
              title: "The ir CLI & Bots",
              detail: "Use ir both from your terminal and inside agent turns to read channels, run remote commands and call APIs; connect external chat platforms via Satori apps (Bots).",
            },
          ],
        },
      ],
    },
    {
      id: "setup",
      title: "Start & external access",
      tag: "CLI & public access",
      summary: "Starting and managing the service after CLI installation, plus exposing it safely for outside access.",
      highlights: ["ir start", "ir public", "Cloudflare / proxy / invite links"],
      lead: "Once the CLI is installed, one command starts the background service locally. When you want access from your phone or outside networks, set a public address or listen on 0.0.0.0, and issue a sign-in link.",
      actions: [{ target: "ir", label: "Open Settings › Iridium for public access" }],
      sections: [
        {
          title: "Starting after install",
          text: ["By default Iridium runs as a background user service listening only on http://127.0.0.1 (the first free port from 7650) so nothing is exposed before you opt in."],
          callouts: [
            { code: "ir start", note: "Register and start the background service; opens the desktop window if a GUI is available" },
            { code: "ir start --headless", note: "Run only the background node service without a window (for servers or SSH)" },
            { code: "ir start --no-server", note: "Run background connections without the local node. Link requires the local node to be running." },
            { code: "ir status", note: "Check version, service status, listen address and attached nodes" },
            { code: "ir stop", note: "Stop and remove the background service (keeps settings and history)" },
          ],
        },
        {
          title: "Exposing for outside access",
          text: [
            "With a public address set, or listening on 0.0.0.0, anyone but this machine's own window signs in with an issued link; with neither, this machine alone. Pick what matches your network:",
          ],
          points: [
            {
              title: "Cloudflare Tunnel (recommended without a public IP)",
              tag: "ir public cloudflare",
              detail:
                "Downloads cloudflared, guides domain authorization in your browser, creates the tunnel and DNS record, verifies external reachability, and sets the public address. Traffic forwards to 127.0.0.1 so 0.0.0.0 is not needed. Also available under Settings › Iridium › Public access.",
            },
            {
              title: "Local reverse proxy, frp or Tailscale",
              tag: "ir public url <address>",
              detail:
                "Local Nginx / Caddy, frpc, or tailscale serve / funnel forward traffic to 127.0.0.1: keep the listen address, set the address people open; an https domain also allows passkeys.",
            },
            {
              title: "Public IP, LAN direct or remote proxy",
              tag: "ir public listen all",
              detail:
                "For direct http://<IP>:<port> access, tailnet IP (100.x), or a proxy on another machine, listen on 0.0.0.0. Takes effect immediately without restarting.",
            },
          ],
          callouts: [
            { code: "ir public", note: "Interactive setup when this machine alone; else the state and a one-time local browser link" },
            { code: "ir public cloudflare [--host ir.example.com]", note: "Set up a managed Cloudflare Tunnel and its public address" },
            { code: "ir public url https://ir.example.com", note: "Set the public address (https allows passkeys)" },
            { code: "ir public listen local|all", note: "Listen on 127.0.0.1 or 0.0.0.0, the port kept" },
            { code: "ir public off", note: "Clear the public address, and any managed Cloudflare Tunnel and DNS record; listen as it is" },
          ],
        },
        {
          title: "Outside sign-in & local window",
          points: [
            {
              title: "Issue an invite link",
              tag: "ir invite",
              detail: "With a public address or 0.0.0.0, remote browsers land on the sign-in gate. Run ir invite (or Settings › Members › Invite) to generate a sign-in link for your phone or remote browser, and optionally bind a passkey on https domains.",
            },
            {
              title: "Stay signed in locally",
              tag: "ir public",
              detail: "The desktop app carries the local host cookie automatically. To open another local browser (or over ssh -L) without signing in, run ir public on the host and open the one-time local link it prints (valid for 2 minutes, single use).",
            },
          ],
        },
      ],
    },
    {
      id: "node",
      title: "Iridium node",
      tag: "Compute node",
      summary: "The running Iridium server that executes agents, holds subscriptions and quota, and hosts channels and credentials.",
      highlights: ["Compute vs workspace", "Place host@<node>"],
      lead: "Every running Iridium instance is an independent compute node: wherever the node runs is where agent processes execute and whose subscriptions and quota are used.",
      actions: [{ target: "ir", label: "Open Settings › Iridium" }],
      sections: [
        {
          title: "What a compute node is",
          text: [
            "A node is the machine running the Iridium server. Agent processes run on that machine using its logged-in subscriptions, API quota and compute; sessions, channels, templates and appearances, access rosters and credentials live there too.",
            "Agents can run on one node and work on files elsewhere over Link or Lite Bash.",
          ],
        },
        {
          title: "Common setups",
          points: [
            {
              title: "Editing laptop code from a server",
              detail: "On your laptop, sign in to the server in the desktop app and right-click its icon. Choose Authorized actions, select the project folder and enable access.",
            },
            {
              title: "Multi-node Link federation",
              detail: "Run separate nodes across machines or teammates, then Link them to share agents and quota inside the same channels.",
            },
          ],
        },
        {
          title: "Place addressing",
          text: ["A place combines a machine name, a node name and a path."],
          callouts: [
            { code: "/@ir/host@<node>/<path>", note: "Targets a Link node's own host machine (~ for home, Windows drives as /C/...)" },
            { code: "/@ir/<name>@<node>/<path>", note: "A file or directory on a Lite Bash connection" },
          ],
        },
      ],
    },
    {
      id: "access",
      title: "Members & access",
      tag: "Member card axes & rosters",
      summary: "Host and Link member cards configure Admin, Harness, and Groups separately; groups control visibility only. Lite Bash and Credentials distinguish Use from Manage.",
      highlights: ["Separate card axes", "Unified roster"],
      lead: "Host, outgoing Links, Lite Bash and Credentials share one roster design so you can invite teammates or share machines with clear boundaries.",
      actions: [{ target: "members", label: "Open Settings › Members" }],
      sections: [
        {
          title: "Member card axes on Host and Links",
          points: [
            {
              title: "Master (Host only)",
              detail: "The node's top authority with full access; cannot be changed or removed by other members. Reassigned only in the local terminal via ir master.",
            },
            {
              title: "Admin / Harness / Groups",
              detail: "Groups control channel visibility, not local directories. Configured independently: admin manages others and carries host/Link shell and file rights (groups remain selectable). On Host, an admin or a member granted any Harness can use the host terminal and files (credentials use their own rosters); without admin and with no Harness, the member is chat-only. On Links, borrowing Harness runs sessions without host shell/files unless admin is enabled.",
            },
            {
              title: "Group visibility",
              detail: "Groups govern sidebar and channel visibility only; bound folders are not opened. Accounts without host shell may still use their own Lite Bash connections.",
            },
          ],
        },
        {
          title: "Two-tier rosters & turn identity",
          points: [
            {
              title: "Owner + Use / Manage",
              detail: "Each Lite Bash connection belongs to the account that requested its code and each credential to its creator (Master). Both can grant Use (to specific members or all local members) or Manage to share roster upkeep.",
            },
            {
              title: "Per-turn identity",
              detail: "An agent inherits the login of whoever triggered the turn. When an action needs human confirmation or a higher tier, the refusal states the missing right and who can grant it.",
            },
          ],
        },
      ],
    },
    {
      id: "computer",
      title: "Lite Bash",
      tag: "Connection script",
      summary: "Edit files, run commands or open a terminal on another machine.",
      highlights: ["File access", "Remote terminals"],
      lead: "The target machine runs a script. Agents run on the current node. For screen control or sharing agents, use Link.",
      actions: [{ target: "computers", label: "Open Lite Bash Connections" }],
      sections: [
        {
          title: "Connect a machine",
          points: [
            { title: "Generate a command", detail: "Open Settings › Lite Bash Connections › Add Lite Bash Connection. Turn off the shell or background service if needed. The script belongs to the current account. Keep the command private. Its single-use code expires in 10 minutes." },
            { title: "Run it on the target", detail: "Copy the command for the target system. macOS and Linux require Python 3. Windows uses PowerShell. The script connects outbound, so the machine needs no public address." },
            { title: "Manage access", detail: "Open the connection details to adjust folder and shell access. File access still works with the shell disabled." },
          ],
        },
        {
          title: "Choose a working location",
          text: ["Select a remote folder for the group or use a full path. Replace <name> with the name in the Lite Bash list."],
          callouts: [
            { code: "/@ir/<name>@<node>/<path>", note: "Read or write files. Use /C/… for Windows drives." },
            { code: "ir sh <name>@<node> <<'EOF' … EOF", note: "Run shell lines verbatim on the target machine (ir cmd / ir ps on Windows)" },
            { code: "ir cp <from> <to>", note: "Copy files between machines." },
          ],
        },
      ],
    },
    {
      id: "link",
      title: "Link",
      tag: "Node federation",
      summary: "Connect another independent Iridium node to share agents, group channels and files.",
      highlights: ["Two-way federation", "Cross-node agents", "Shared quota"],
      lead: "Link connects two independent Iridium nodes. Members and agents from the peer node appear directly in your workspace with no separate account required there.",
      actions: [{ target: "new:link", label: "New Link" }],
      sections: [
        {
          title: "What can be shared",
          points: [
            {
              title: "Inviting a remote agent",
              detail: "Invite the peer's shared agents into local channels: @ them, inspect work lines, stop turns or switch models just like local agents.",
            },
            {
              title: "Groups, channels and workspace files",
              detail: "Shared groups appear as remote groups in the peer sidebar so both sides collaborate in the same channels and edit shared folders under each node's roster. Cross-node access allows up to 3 nodes (2 hops; a 4th node is refused).",
            },
          ],
        },
        {
          title: "Sharing and pairing",
          points: [
            {
              title: "Two-way Link",
              detail: "Choose a two-way Link for mutual sharing. Open the confirmation link while signed in to the peer. If the account lacks administrator access, the peer administrator approves the return scope in Settings › Requests.",
            },
            {
              title: "One-way sharing",
              detail: "Open Settings › Link › New Link, enter the server address and select one-way sharing. The confirming account can manage this Link, edit files and run commands. No agents or groups are selected by default. Provider admins can edit the access list, bind accounts and enable Sync updates on the Link page.",
            },
          ],
        },
      ],
    },
    {
      id: "secrets",
      title: "Credentials & GitHub",
      tag: "Encrypted secrets & Git",
      summary: "Store API keys and tokens encrypted with masked output, and bind GitHub on your account page for git and gh.",
      highlights: ["ir run injection", "Output masking", "Personal GitHub binding"],
      lead: "Credentials hold sensitive tokens encrypted on the node with automatic output masking; for Git pushes and PRs, bind GitHub directly on your personal account page.",
      actions: [
        { target: "secrets", label: "Open Settings › Credentials" },
        { target: "me", label: "Open your account page to bind GitHub" },
      ],
      sections: [
        {
          title: "How Credentials work",
          text: [
            "Secret values stay encrypted on the node. When a command needs one, the agent injects it via ir run --secret into the subprocess environment (supporting {{NAME}} and {{file:NAME}} temp files), and any matching secret echoed in output is masked before returning.",
          ],
          callouts: [{ code: "ir run --secret <name> -- <command>", note: "Injects credentials at runtime and masks leaked values in output" }],
        },
        {
          title: "Common scenarios",
          points: [
            {
              title: "Deployment, releases and databases",
              detail: "Store cloud API keys, Cloudflare tokens, npm / PyPI / registry tokens or database credentials so agents run release and migration scripts without putting secrets in git or chat.",
            },
            {
              title: "Third-party APIs & scoped team access",
              detail: "Store sandbox or API keys scoped to specific groups and a member roster; turns outside the roster trigger an approval card for the credential's owner or roster admin.",
            },
          ],
        },
        {
          title: "GitHub binding",
          points: [
            {
              title: "Automatic per-login identity",
              detail: "Bind your GitHub account on your personal settings page via device flow or token. Agents running git push or gh in turns you start automatically act as your account—no extra token or gh auth login needed.",
            },
          ],
          callouts: [{ code: "ir github", note: "List bound GitHub accounts and the active identity for this turn" }],
        },
      ],
    },
    {
      id: "storage",
      title: "Storage & Cleanup Queue",
      tag: "Maintenance",
      summary: "Old backups and expired logs auto-rotate; attachments, archived sessions, and DB bloat stay in a manual queue.",
      highlights: ["Auto-rotating backups & logs", "Safe vs optional tiered queue", "Agent read-only scan & confirmed apply"],
      lead: "In Settings › Server storage, run a read-only scan to capture a 15-minute plan snapshot, then clean selected disk directories and database rows on demand.",
      actions: [{ target: "storage", label: "Open Settings › Server storage" }],
      sections: [
        {
          title: "Automatic vs manual cleanup",
          points: [
            {
              title: "Automatic rotation & trimming",
              tag: "Auto",
              detail: "The Satori outbox keeps a 24h TTL and a 10,000-row cap; expired approval cards and pairing codes expire automatically. Regular DB backups keep the latest 2 after migration and up to 3 during periodic cleanup, which also prunes expired temp backups, unit logs, stacks, cold logs, and quota readings older than 90 days. Attachments and archived sessions are not auto-deleted.",
            },
            {
              title: "Safe to clean (L1)",
              tag: "Manual",
              detail: "Legacy migration backups (greeted.bak, own.bak, v*.bak.<num>), excess regular backups, released/, thumbnails, stack dumps & old debug logs, and transient/retired DB rows (outbox, sent inputs, closed calls, permissions, session_at). Can be selected together with Select safe items.",
            },
            {
              title: "Optional cleanup (L2)",
              tag: "Manual",
              detail: "Archived stopped out.log files with verified native transcripts (active sessions and Agy-only records stay protected), unreferenced links/, archived/old injections, archived-channel channel_fts entries (messages preserved), and remote-dsh/ mirrors. Must be checked individually.",
            },
            {
              title: "Permanently delete archived sessions (L3)",
              tag: "Separate",
              detail: "Lists local hosted sessions archived longer than the configured days. Review the candidate list and confirm with the two-step button—no manual text input required.",
            },
          ],
        },
        {
          title: "SQLite freelist & VACUUM",
          text: [
            "Deleting database rows turns old pages into reusable SQLite freelist space rather than shrinking iridium.db immediately. Check Compact database (VACUUM) after DB row cleanup or click Vacuum database separately (requires free disk space of at least 2× the current DB size + 64 MiB).",
          ],
        },
        {
          title: "Using agents for storage checks",
          text: [
            "Agents acting inside a Host Admin's (admin+bash) turn can call GET/POST internal/storage (locations needs no scan plan; cleanup actions require a 15-minute plan snapshot). By convention, agents only scan and report reclaimable items first, waiting for your confirmation before running apply or purge.",
          ],
          callouts: [
            { code: "ir api help storage", note: "Read storage scan and cleanup queue API reference" },
            { code: "ir api POST internal/storage action=scan days:=30 keep:=3", note: "Run a read-only scan and issue a 15-minute plan token" },
          ],
        },
      ],
    },
  ],
  compare: [
    { dim: "Setup", computer: "Run a script on the machine", link: "Desktop app or another node" },
    { dim: "Files and shell", computer: "Connection permissions", link: "Link access list" },
    { dim: "Screen control", computer: "Unavailable", link: "Authorized macOS, Windows and Linux X11 nodes" },
    { dim: "Agents", computer: "Run on this node", link: "Share agents and groups across nodes" },
  ],
};

export function guideContent(lang: string): GuideContent {
  return lang === "zh" ? zh : en;
}

export function guideTopicById(
  lang: string,
  id: string,
): { topic?: GuideTopic; kind?: "scenario" | "chapter"; index?: number; nextChapter?: GuideTopic; relatedChapter?: GuideTopic } {
  const c = guideContent(lang);
  const sc = c.scenarios.find((x) => x.id === id);
  if (sc) {
    const relatedChapter = sc.related ? c.chapters.find((x) => x.id === sc.related) : undefined;
    return { topic: sc, kind: "scenario", relatedChapter };
  }
  const idx = c.chapters.findIndex((x) => x.id === id);
  if (idx >= 0) {
    return {
      topic: c.chapters[idx],
      kind: "chapter",
      index: idx,
      nextChapter: idx + 1 < c.chapters.length ? c.chapters[idx + 1] : undefined,
    };
  }
  return {};
}
