# 更新日志

给人看的每版改了什么（kumo，2026-12-07）。正式版发布时，同一份日志也会放在 GitHub Release 说明里。

- 每版一个文件 `changelog/<版本>.md`（`0.2.120.md`，不带 `v`），编进二进制，`GET /v1/internal/changelog` 给网页（新的在前），首页的“更新日志”读它。
- 文件只有两段 `## zh`、`## en`，每段是 `- ` 开头的条目，别的行不收：

  ```
  ## zh

  - 新增 空频道里选角色卡，随第一句话一起邀请

  ## en

  - Added Pick role cards in an empty channel, invited as you send
  ```

- 每条以类别开头，后面空一格：新增 / 改进 / 修复 / 移除（Added / Changed / Fixed / Removed）。类别后的字不带句号。两种语言条数相同、类别逐条对应；同类的条目挨在一起，按新增、改进、修复、移除排（kumo，2026-12-08）。
- 每一版的第一行固定是一句提醒（kumo，2026-12-09）：“本软件仍在内部测试、高速迭代中，请谨慎选择使用，以免带来不必要的损失”。由网页画（`LogLines`，`home.early`），不写进各版的文件。
- 历史从 0.2.120 起（v0.2.119 之后的改动），不补旧版。
- 检查是 `changelog.Parse`，测试和脚本共用：平时 `go test ./changelog` 只查格式；发版时要发的那一版必须有文件，没有或格式不对测试不过。release.yml 由标签触发（`GITHUB_REF_TYPE=tag`，查那个标签）；`scripts/preflight.sh` 带 `IRIDIUM_RELEASE=next`（HEAD 上有标签查它，否则查比最新标签新的文件，没有就是下一个补丁版）；`IRIDIUM_RELEASE=0.3.0` 指定一版。
- 改了用户看得见的东西，就在下一版的文件里加一条；还没有文件就新建。
- Beta 版（main 每次推送自动构建的 `b.<7 位提交哈希>`，kumo，2026-12-09）不要求更新日志；它的改动记在下一个正式版的文件里。

## 发版时

只在 `AGENTS.md`“Releases”允许时（kumo，2026-12-11）：0.2.xxx 由负责人（kumo、WindowsSov8、otae-c、StarFreedomX）在 Ir 里要、被反问一次后确认；0.3.0 只有 kumo 在 Ir 里明说。别的时候合并、推送都只是 Beta，不打标签、不写这一版的文件。

1. `scripts/changelog.sh draft`：要发的版本、规则、模板和上一版以来的提交（只打印，不写文件）。
2. 按提交写 `changelog/<版本>.md`：用户看得见的变化，不是一条提交一条；版本内来回改的不写。
3. `scripts/changelog.sh check`：所有文件的格式，和这一版有文件；错处逐行列出。preflight 先跑它。
4. 提交，`scripts/preflight.sh`（在 HEAD 的干净克隆上跑 CI 的检查，抓漏提交的文件），然后 `git push origin main vX.Y.Z` 一次推上去：release.yml 发布前会再跑同样的检查，不用先等 CI。

- 失败的版本（发布前 CI 失败）修好后标签移到新提交（`git tag -f vX.Y.Z`），版本和文件不变；修复用户看得见就改这个文件。先移标签再跑 check / preflight，它们按 HEAD 上的标签查。
- 只有内部改动的版本也要一条：`- 改进 内部修复与维护` / `- Changed Internal fixes and upkeep`。
