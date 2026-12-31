# lc v2.51.0 — 默认关闭的可选每账户管理员登录失败节流

发布日期：2027-01-01。

本版为内嵌面板的 `POST /api/auth/login` 增加**默认关闭**的实验性每账户连续
失败节流。`v2.50.0` 的登录结果审计环明确不是限速或锁定；本版在不改变默认
认证行为的前提下，提供一个由 `lcd` 启动参数显式开启的低复杂度减速带，并在
登录页对 `429` 显示独立中英文提示。它不改变任何数据面、LC-1 线协议、传输、
客户端、RBAC 角色或持久化结构。

## 面板行为与边界

- **开关**：`-login-throttle-failures N`（环境 `LC_LOGIN_THROTTLE_FAILURES`，
  默认 `0` 关闭；开启取 `1..100`）与 `-login-throttle-seconds S`（环境
  `LC_LOGIN_THROTTLE_SECONDS`，默认 `300`；开启时取 `1..86400`）。只设
  seconds 不设 failures 仍关闭；failures 非零而 seconds 为 `0` 或越界、
  或任一参数越界/非整数时 `lcd` 启动失败。两种部署脚本只为新安装的环境
  文件预置空值，已有安装需手工编辑并重启。
- **键**：内置主管理员固定一个独立键；命名登录按去首尾空白后与登录一致的
  大小写不敏感名称归并；未通过名称校验（空、超长或含控制字符）的尝试共享
  一个 `invalid` 桶，不与任何真实账户混用。未知但格式合法的名称各自计数，
  与真实账户返回同样的状态，避免以锁定行为区分账户是否存在。计数按尝试的
  账户名而不是来源 IP、Cookie 或 User-Agent。
- **状态机**：只统计被拒绝的凭据尝试。每次失败把该键的连续失败数加一并把
  “最后失败时间”设为本次；该次失败若达到阈值，**当次**在完成本次口令
  校验与约 180 ms 延迟后返回 `429`，随后锁定窗口内的请求直接返回同样的
  `429`，不再运行 Argon2id/占位 KDF、不等待、不建会话。`429` 响应带
  向上取整的整数秒 `Retry-After`（至少 `1`）与
  `{"error":"too many failed sign-in attempts; try again later"}`，不写会话
  Cookie；锁定窗口内即使口令正确也拒绝，且不延长原截止时间。阈值以内的
  失败保持约 180 ms 延迟与 `401 {"error":"invalid credentials"}`。锁定到期
  后该键重新计数；一次完整成功的登录（会话创建与登录结果落盘均成功）立即
  清除该键计数；凭据正确但会话创建或登录结果落盘失败（`500`）不重置计数。
- **有界与易失**：表仅在进程内存，最多 **1024** 个键；距最后失败超过一个
  锁定窗口的条目视为过期并删除，满时先清理过期项，仍有压力才淘汰最后失败
  最早的条目。`lcd` 重启、多实例或另一进程不共享计数；容量淘汰或重启可让
  已锁定账户提前恢复尝试。该表不写入 `panel.json`，不改变状态版本或快照
  结构。
- **审计**：`429` 与其它登录结果一样尽力记入 `v2.50.0` 的登录结果环，
  `outcome` 为 `failure`、`status` 为 `429`、尝试名与对应 `401` 相同，不含
  角色或内部 `operator`；落盘失败不改变 `429`。它不进入操作变更审计。
  达到阈值那次不再记 `401` 而是记 `429`；锁定窗口内每次被拒请求各记一条
  `429`，可填满 128 条环，故环仍不是限流证据。
- **前端**：登录页在非初始化流程收到 `429` 时显示独立中英文提示
  `loginThrottled`（“失败次数过多，请稍后再试。” / “Too many failed
  attempts. Try again shortly.”），其它失败仍显示原有通用文案；不新增控件，
  也不在浏览器倒计时或缓存锁定状态。
- **边界**：默认关闭时行为与旧版逐请求一致。开启后它是针对在线口令猜测的
  低复杂度减速带，不是完整防护：匿名攻击者可故意让一个已知账户名（包括
  内置主管理员）在锁定窗口内暂时无法登录；不限制不同名称、不同实例、重启
  后的猜测；首次达到阈值前的尝试仍消耗 Argon2id 内存与 CPU；不按 IP、不封禁
  来源、不告警、不持久化锁定、不防离线破解弱口令。它不改变 `v2.50.0`
  审计环容量、`v2.24.0` RBAC 或主口令策略，也不把面板变成可安全暴露到公网
  的服务。

## 兼容与回退边界

- 默认 `0` 关闭，旧启动脚本、环境文件、`panel.json`、客户端 bundle、
  `lc://`/`lc1://` 链接与发布资产结构均不变；不需要迁移数据目录或重新生成
  身份。旧版 `lcd` 不认识新参数会在启动时拒绝，但默认不设置即保持原行为。
- 现有认证、Argon2id、命名账户、角色矩阵、会话 Cookie、登出、到期/轮换
  撤销与 `/api/audit`、`/api/auth-audit` 语义不变；节流表不参与授权、
  业务回滚或审计持久化。
- 关闭该功能只需把 `LC_LOGIN_THROTTLE_FAILURES` 恢复为 `0`/空并重启；这会
  同时清空内存表。它不扩展到 `lc fleet`、本地 SOCKS5、LC-1 数据面、自更新
  或 Webhook 事件。LC-REALITY、TUN、第三方订阅、ECH、XHTTP 与后量子证书等
  仍未实现。

## 代码范围与回归验证

- 后端新增 `internal/panel/login_throttle.go`（内存有界表、固定窗口、
  向上取整 `Retry-After`、最旧淘汰与 nil-safe 方法）；`internal/panel/app.go`
  持有实例，`bootstrap.go` 校验选项，`cmd/lcd/main.go` 新增两个参数与
  环境变量解析，`api.go` 在主管理员与命名登录路径接入锁定检查、失败计数、
  `429` 审计与完整成功后的重置。
- 前端修改 `webui/src/Auth.tsx`（`ApiError` 状态 `429` 时显示独立文案）与
  `webui/src/i18n.ts`（英文/简体中文成对 `loginThrottled`）。
- 新增 `internal/panel/login_throttle_test.go`，托管 Go 测试覆盖：默认关闭
  与 nil 安全、阈值/固定窗口/不延长/过期/重置状态机、1024 键有界与先清
  过期再淘汰最旧、主管理员 `401→429→Retry-After→恢复→成功重置` 与审计
  状态序列、命名账户大小写/空白归并、未知合法名独立与非法名共享桶、
  成功但审计落盘失败不重置、选项校验与默认 `NewApp` 不开启。
- 新增 `e2e/tests/login-throttle-panel.spec.js`，两档真实 Chromium 验收各自
  用刚安装的 `lcd` 显式传入 `-login-throttle-failures 3 -login-throttle-seconds 3`，
  在临时目录与空闲回环端口验证独立节流提示、锁定期间正确口令被拒且无会话
  Cookie、`429`/`Retry-After`/无 `Set-Cookie`、到期后恢复登录及
  `/api/auth-audit` 中两条 `401` 与三条 `429` 失败加最新成功记录。
- 同步 `scripts/deploy.sh`、`scripts/deploy-rootless.sh`（新安装环境模板预置
  空项）、`README.md`、`docs/DASHBOARD.md`、`docs/RBAC.md`、
  `docs/DEPLOYMENT.md`、`docs/DEPLOYMENT_SMOKE.md`、`docs/LC_VNEXT.md` 与
  本发布说明。所有编译、测试、构建、真实安装与浏览器验收只在 GitHub
  Actions 执行；本地只做 `gofmt`、`git diff --check`、`sh -n` 与
  `node --check` 静态检查。

## 候选与正式证据

功能提交 `a63644c4d2c11a9f34500a4ca80012c78ba328d5`
（`feat(panel): add opt-in per-account sign-in failure throttle`）在 `main`
上的候选运行全部成功（以下时间为北京时间）：

- [Test 53045701118](https://github.com/LegspCpd/lc/actions/runs/53045701118)
  于 06:05:17–06:07:11 完成，三个作业成功：Dashboard（typecheck + Vite，
  06:05:19–06:05:30）、Test（Linux amd64，06:05:35–06:06:24）与
  Race/格式化/shell/浏览器测试语法（06:05:36–06:07:10）；常规测试与竞态
  作业编译并运行全部既有 Go 测试及新增
  `internal/panel/login_throttle_test.go`。
- [Build 53045701123](https://github.com/LegspCpd/lc/actions/runs/53045701123)
  于 06:05:17–06:06:24 完成，18 个作业全部成功。
- [Acceptance and Release 53045849640](https://github.com/LegspCpd/lc/actions/runs/53045849640)
  于 06:06:26–06:09:53 完成暂存产物核验与默认/rootless 两档真实 Chromium
  验收，三个适用作业成功；发布与两档公开下载冒烟共三个作业因 `main`
  非标签运行按设计跳过。打包阶段记录 `Packaged v0.0.0-edge.255: 36`，
  amd64 归档摘要校验 `OK`。两档真实 Chromium 均通过 5 个场景（默认
  `5 passed (53.5s)`、rootless `5 passed (57.1s)`），其中新增
  `e2e/tests/login-throttle-panel.spec.js` 以刚安装的 `lcd` 显式开启节流并
  验证独立锁定提示、`429`/`Retry-After`、到期恢复与登录结果审计。

本地只执行 `gofmt`、`git diff --check`、`sh -n` 与 `node --check` 等静态
检查；编译、测试、竞态检测、构建、安装、真实 Chromium 与公开下载证据均
来自 GitHub Actions。

### 正式标签与公开产物

附注标签 `v2.51.0`（标签对象
`3278fe21ec52a2822cf41401e41fd27689c7669c`）指向上述提交
`a63644c4d2c11a9f34500a4ca80012c78ba328d5`。

- [Test 53046558236](https://github.com/LegspCpd/lc/actions/runs/53046558236)
  三个作业全部成功：Dashboard（06:12:10–06:12:20）、Linux amd64 测试
  （06:12:22–06:13:22）与 Race/格式化/shell/浏览器测试语法
  （06:12:23–06:14:03）。
- [Build 53046558133](https://github.com/LegspCpd/lc/actions/runs/53046558133)
  于 06:12:08–06:13:22 完成，18 个作业全部成功。
- [Acceptance and Release 53046717877](https://github.com/LegspCpd/lc/actions/runs/53046717877)
  attempt 1 的暂存核验与两档真实 Chromium（默认 `5 passed (55.2s)`、
  rootless `5 passed (49.0s)`）均成功，但 `Publish tagged release assets`
  在创建公开 Release 时收到 GitHub API
  `HTTP 500 (https://api.github.com/repos/LegspCpd/lc/releases/505887087)`
  而失败，两档公开下载作业随之跳过。对失败作业执行 attempt 2 重跑后整体
  成功，六个作业全部成功（前三个沿用 attempt 1 的成功结果，发布与两档
  公开下载在 attempt 2 执行）：

| 作业 | 北京时间 | 验证内容 |
| --- | --- | --- |
| Verify tests and stage artifacts | 06:13:26–06:14:46 | 核对测试、打包并校验暂存产物，`Packaged v2.51.0: 36`，`lc-linux-amd64.tar.gz: OK` |
| Default install + real Chromium acceptance | 06:14:49–06:16:39 | 默认安装与真实 Chromium，`5 passed (55.2s)` |
| Rootless user install + real Chromium acceptance | 06:14:48–06:16:05 | rootless 安装与真实 Chromium，`5 passed (49.0s)` |
| Publish tagged release assets | 06:23:08–06:24:06 | 重跑后创建公开 Release 并上传正式资产 |
| Download published Linux release and smoke-test install | 06:24:08–06:24:33 | 从公开 Release 安装、systemd 健康、自更新并清理 |
| Download published Linux release and smoke-test rootless install | 06:24:08–06:24:20 | 无 sudo 公开下载、校验、启动并卸载 |

两档安装验收的暂存 `lc-linux-amd64.tar.gz` 摘要均为
`9d8c429ec702500b47cd6882730a51712a36c0f3951b76316eedd2ce43940b71`，与
公开归档一致。公开下载默认安装作业先由安装器装入 `v2.51.0`，日志确认
`lc is up to date (v2.51.0; checked v2.51.0)`，随后对以 `v2.6.0` 初始化的
隔离目录执行公开 Release 自更新，报告
`updated lc and lcd to v2.51.0; restart any running lcd service to use the new binaries`，
最终输出 `Verified published v2.51.0: pinned binaries, first install, systemd
startup, loopback auth boundary, health, idempotent redeploy and public-release
self-update.`；rootless 作业输出 `Verified published v2.51.0 without root:
public download, checksum, rootless startup, profile/version health, auth
boundary and cleanup.`。

公开 Release [lc v2.51.0](https://github.com/LegspCpd/lc/releases/tag/v2.51.0)
（ID `505891557`，node `RE_kwDOWlC9dM4eJ0rl`）于北京时间 06:24:03 发布
（`published_at` `2026-12-31T22:24:03Z`），非草稿、非预发布；GitHub
`releases/latest` 此时返回 `v2.51.0`。API 报告 **36 个资产、271508165 字节**，
全部带 `sha256:` 摘要。已从公开 Release 下载全部 36 个文件到隔离目录独立
复算：本地 SHA-256 与 API `digest` 及大小逐项一致，36/36 无缺失、零不匹配；
`SHA256SUMS` 的 17 条归档记录和 17 个独立 `.sha256` 均与 API 摘要一致；
17 个归档均可读取，根目录与归档名匹配，每个都含 `lc`、`lcd`、Linux 的
`lc-user`、`LICENSE`、`README.md` 与 `docs/RELEASE_v2.51.0.md`，不含历史
`RELEASE_*.md`。各归档成员数为 **23–24 项**（`lc-linux-amd64.tar.gz` 为
24 项），全部不高于旧读取端的 64 项上限。作为定位值，公开
`lc-linux-amd64.tar.gz`（16688947 字节）SHA-256 是
`9d8c429ec702500b47cd6882730a51712a36c0f3951b76316eedd2ce43940b71`，
`install.sh`（7862 字节）是
`55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`，
`SHA256SUMS`（1506 字节）是
`5218bfef2fbd72bcef8771f5cdf22b9ff9f770b79453cb090f8f72309f2656eb`。

这些证据确认本版节流状态机、前端 `429` 提示、审计接入、回归、构建、
两档安装与真实 Chromium、公开下载与自更新以及独立资产校验通过。归档内
`docs/RELEASE_v2.51.0.md` 是发布时的版本，本节证据在发布后回填；回填提交
只改文档，不改变已发布的二进制或资产。节流默认关闭且仅保存在进程内存，
是针对在线口令猜测的低复杂度减速带，不是完整防护，也不把面板变成可安全
暴露到公网的服务。
