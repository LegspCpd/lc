# lc v2.53.0 — 命名运维账户可选 TOTP 的一次性恢复码

发布日期：2027-01-01。

本版为 `v2.52.0` 引入的命名 `admin`/`viewer` 可选 TOTP 第二因子增加
**一次性恢复码**，用于验证器不可用时替代动态码完成第二因子。确认启用 TOTP
时自动生成一套 10 枚恢复码并仅在响应中明文显示一次；管理员也可在两步验证
对话框重新生成整套恢复码。恢复码只以加盐键控摘要保存在 `panel.json`，
每枚只能登录一次。未启用 TOTP 的命名账户与内置主管理员仍仅需/仅使用口令；
没有新增启动参数或环境变量，不改变默认认证行为、RBAC 角色矩阵、LC-1 线
协议、传输、客户端 bundle 或数据面。

## 面板行为与边界

- **生成与格式**：确认启用 TOTP 时，服务端用 CSPRNG 生成 10 枚互不相同的
  10 位 Crockford 风格 Base32 恢复码（字母表
  `ABCDEFGHJKMNPQRSTVWXYZ0123456789`，不含 `I`/`L`/`O`/`U`，随机字节取低
  5 位），并向该套恢复码配一个 16 字节随机盐。每枚恢复码以
  `HMAC-SHA256(盐, 规范化码)` 的十六进制摘要保存到 `panel.json` 的
  `totp_recovery_hashes`，盐保存到 `totp_recovery_salt`；**不保存明文**。
- **一次性披露**：`POST /api/operators/{id}/totp/confirm` 成功时返回
  `200 {"operator":…,"recovery_codes":[…10 枚，"XXXXX-XXXXX"…]}`；这是新
  恢复码明文唯一一次经 API 返回。响应不被账户列表、审计或登录结果环复写。
- **重新生成**：`POST /api/operators/{id}/totp/recovery-codes`（仅管理员）
  为已启用 TOTP 的命名账户生成并替换整套恢复码与盐，返回同样的
  `{"operator":…,"recovery_codes":[…]}`。旧未使用码立即失效，新明文仅此
  一次返回；验证器密钥、已用时间步、既有登录会话与其他账户保持不变，不
  撤销任何会话。未启用（含仅有待确认密钥）返回 `409`；viewer 返回 `403`。
- **登录**：启用 TOTP 的命名账户在口令正确后可在
  `POST /api/auth/login` 附带可选 `"recovery_code":"XXXXX-XXXXX"`。该字段
  去除首尾空白后非空时优先走恢复码路径（优先于 `totp`），为空时保持
  `v2.52.0` 动态码路径。输入不区分大小写，接受带连字符、无连字符以及空格/
  制表符分隔；只接受字母表内 10 位字符。匹配逐条以常量时间比较。匹配失败、
  已使用、已因重新生成作废或畸形返回
  `401 {"error":"invalid recovery code","code":"invalid_recovery_code"}`。
  口令错误、未知名称、停用或已删除账户仍返回通用
  `401 {"error":"invalid credentials"}`，不泄露账户是否启用 TOTP。
- **消费与落盘**：匹配成功后在创建会话与写登录结果审计之前，先原子落盘
  移除该枚摘要；同一码随后重放（含重启后）不再匹配。移除摘要落盘失败时
  回滚内存值并返回 `500 {"error":"could not save two-factor state"}`，不建
  会话、不写会话 Cookie、不消耗该码，恢复磁盘后同一码可重试。摘要移除已
  落盘而随后的会话创建或登录结果审计失败（`500`）时，该码不回滚
  （fail-closed）。恢复码登录不写入或推进 TOTP 已用时间步，动态码与恢复码
  互不消耗对方的可用性（重新生成恢复码才会作废旧恢复码）。
- **账户视图**：命名账户 DTO 新增只读 `totp_recovery_remaining`，仅表示
  当前已启用账户未使用的恢复码数量；未启用或待确认时为 `0`。列表、审计与
  登录结果均不返回盐、摘要或明文。从 `v2.52.0` 升级的已启用账户初始恢复码
  数量为 `0`，管理员打开两步验证对话框点击“重新生成恢复码”即可生成一套。
- **停用**：`DELETE /api/operators/{id}/totp`（仅管理员）关闭 TOTP 时一并
  清除 TOTP 密钥、已用步、恢复码盐与全部摘要，撤销该账户全部会话并返回
  `204`；未启用返回 `409`。停用后恢复仅口令登录。
- **节流与审计**：错误、重用或畸形的恢复码与口令失败、缺失/错误/重放的
  动态码一样计入 `v2.51.0` 默认关闭的可选每账户登录节流；开启时达到阈值或
  锁定期间的请求仍返回 `429` 与 `Retry-After`，锁定请求在匹配恢复码前即被
  拒绝且不消耗码。成功重新生成以 `operator.totp_recovery_regenerate` 记入
  `v2.26.0` 变更审计，仅含元数据与路径，绝不含明文恢复码、盐、摘要、密钥、
  URI 或动态码；被拒绝的请求不记。登录成功/失败继续进入 `v2.50.0` 登录结果
  环，`401` 行不含角色或内部 `operator`，恢复码与盐/摘要不入环。
- **存储与降级**：`panel.json` 命名账户记录新增可省略字段
  `totp_recovery_salt`、`totp_recovery_hashes`，状态版本仍为 `1`；旧文件缺省
  即无恢复码。TOTP 密钥仍与 Webhook 签名密钥同级，以明文保存在权限 `0600`
  的 `panel.json`，没有独立加密；恢复码只存加盐键控摘要，但盐与摘要同在该
  文件中。旧版 `lcd` 不识别新字段，降级后会按仅口令接受已启用账户，并在
  下次保存状态时丢弃 TOTP 与恢复码字段；需要保留时不要直接降级。恢复码盐与
  摘要不计入服务端会话验证器版本，重新生成不撤销会话；确认启用与停用仍显式
  撤销该账户全部会话。
- **前端**：登录页在命名账户名非空时提供“改用恢复码/改用动态验证码”切换，
  恢复码输入框带独立 `recoveryRequired` / `recoveryInvalid` 中英文提示；
  用户名为空的内置主管理员登录不显示这些控件。“运维账户”页的两步验证对话框
  在确认启用或重新生成后切换到锁定的一次性恢复码视图：显示 10 枚恢复码、
  提供“复制全部恢复码”，必须勾选“我已保存这些恢复码”后“完成”按钮才可用，
  按 `Escape` 或点击遮罩不关闭，且不显示设置密钥。已启用视图显示剩余未使用
  数量与“重新生成恢复码”按钮。操作审计页和登录提示均提供成对中英文文案。
- **边界**：恢复码只替代已启用 TOTP 命名账户的一次动态码，不能绕过口令；
  不是无需管理员的自助找回、账户恢复流程、强制 MFA、WebAuthn/通行密钥、
  短信/邮件验证码、OIDC/LDAP/SCIM、设备信任、风险自适应认证或 SSO。没有
  二维码图片、密钥托管、轮换提醒或管理员代输动态码/恢复码。持有管理员会话者
  可为任意命名账户登记、重新生成恢复码或关闭 TOTP，内置主管理员口令始终可
  绕过命名账户的第二因子，因此它不防御主管理员口令泄露、管理员会话被盗、
  主机被控或离线读取 `panel.json`；TOTP 与恢复码也不能抵御实时钓鱼或中继。
  它不保护 LC-1 客户端接入，不改变 `v2.24.0` 角色矩阵，也不把面板变成可安全
  暴露到公网的服务。

## 兼容与回退边界

- 不新增启动参数、环境变量或全局开关；恢复码属于每个已启用 TOTP 的命名
  账户，默认仍不启用 TOTP。未启用 TOTP 的命名账户、内置主管理员、角色矩阵、
  客户端、传输、bundle、链接与发布资产结构均不变，无需迁移数据目录或重新
  生成身份。
- 启用 TOTP 的响应从 `{"operator":…}` 扩展为
  `{"operator":…,"recovery_codes":[…]}`；原有读取 `operator` 字段的调用方
  与前端不受影响。账户 DTO 增加 `totp_recovery_remaining`；旧前端忽略未知
  字段。旧版 `lcd` 不理解恢复码字段，降级时会丢弃，且不会要求恢复码。
- 回退到 `v2.52.0` 或更早版本前，应先由管理员关闭 TOTP 或接受已启用账户
  退回口令/旧行为；降级后恢复码与 TOTP 字段可能丢失。恢复码功能不扩展到
  `lc fleet`、本地 SOCKS5、LC-1 数据面、自更新或 Webhook 事件。
- LC-REALITY、TUN、第三方订阅、Xray 兼容、ECH、XHTTP 与后量子证书等大项
  仍未实现；本版只交付可选 TOTP 的一次性恢复码。

## 代码范围与回归验证

- 后端修改 `internal/panel/totp.go`（恢复码字母表、CSPRNG 生成、规范化、
  加盐 HMAC-SHA256 摘要、常量时间匹配、原子消费与整套替换）、
  `state.go`（`totp_recovery_salt` / `totp_recovery_hashes` 字段、深拷贝与
  停用清理）、`api.go`（`recovery_code` 优先路径、错误码、节流与落盘失败）、
  `app.go`（新路由与审计动作）、`operators_api.go`（确认返回恢复码、
  重新生成处理器、`totp_recovery_remaining` 脱敏 DTO）。
- 前端修改 `webui/src/types.ts`、`api.ts`、`main.tsx`、`Auth.tsx`、
  `Operators.tsx`、`Audit.tsx`、`i18n.ts`、`styles.css`，增加恢复码登录切换、
  锁定的一次性恢复码保存视图、剩余数量与重新生成按钮、新审计动作标签与中英
  文案。
- 扩展 `internal/panel/totp_test.go`，新增
  `TestTOTPRecoveryCodeLifecycle` 并更新既有生命周期断言；覆盖恢复码格式/
  字母表/去重/规范化、确认返回 10 枚且仅一次、剩余数量、无横线小写登录、
  重放/错码/畸形拒绝与无 Cookie、重新生成使旧码立即失效而新码可用且保留
  会话、重启后重放拒绝、坏盘时登录/重新生成/停用回滚、停用清除盐与摘要、
  旧 v2.52 启用但无恢复码账户的兼容、viewer `403`、匿名 `401`、审计动作
  顺序与审计/登录结果/列表脱敏。
- 扩展 `e2e/tests/totp-panel.spec.js`，两档真实 Chromium 验收覆盖：锁定
  保存视图、`Escape` 不关闭、勾选保存后才可完成、恢复码模式切换、空码/
  错码/重用提示与无 Cookie、小写无连字符登录、次枚可用、重新生成后旧码
  失效且新码可登录、剩余数显示、主管理员停用、审计页面新标签与登录/
  操作/列表脱敏。
- 同步 `README.md`、`docs/DASHBOARD.md`、`docs/RBAC.md`、`docs/LC_VNEXT.md`
  与本发布说明。所有编译、测试、构建、真实安装与浏览器验收只在 GitHub
  Actions 执行；本地只做 `gofmt`、`git diff --check`、`sh -n` 与
  `node --check` 静态检查。

## 候选与正式证据

功能提交 `712483319cb98aac3532fdf8dc9a9bda56227612`
（`feat(panel): add one-time TOTP recovery codes`）的首轮候选运行中，
[Acceptance and Release 53108285561](https://github.com/LegspCpd/lc/actions/runs/53108285561)
的暂存核验成功，但默认与 rootless 两档真实 Chromium 均在新增
`e2e/tests/totp-panel.spec.js:421` 失败：审计页面断言命名账户已有 6 条成功
登录，而断言时点实际为 5 条（`Expected length: 6`、`Received length: 5`），
第 6 次是脚本后段停用 TOTP 后的纯口令登录。修复提交
`eb6850bdab1c38eb00bdb81315cac95f7d5c3c51`
（`test(e2e): correct recovery sign-in audit count`）把该断言改为 5 条并
补充注释，未改动产品代码。

修复后的候选运行全部成功（以下时间为北京时间）：

- [Test 53109017916](https://github.com/LegspCpd/lc/actions/runs/53109017916)
  于 15:48:26–15:50:26 完成，三个作业成功：Dashboard（typecheck + Vite，
  15:48:28–15:48:40）、Test（Linux amd64，15:48:42–15:49:42）与
  Race/格式化/shell/浏览器测试语法（15:48:42–15:50:25）；常规测试与竞态
  作业编译并运行全部既有 Go 测试及 `internal/panel/totp_test.go`（含新增
  `TestTOTPRecoveryCodeLifecycle`）。
- [Build 53109017937](https://github.com/LegspCpd/lc/actions/runs/53109017937)
  于 15:48:26–15:49:27 完成，18 个作业全部成功（Dashboard
  15:48:28–15:48:38，Linux amd64 15:48:52–15:49:22）。
- [Acceptance and Release 53109123026](https://github.com/LegspCpd/lc/actions/runs/53109123026)
  于 15:49:29–15:53:44 完成暂存产物核验与默认/rootless 两档真实 Chromium
  验收，三个适用作业成功；发布与两档公开下载冒烟共三个作业因 `main`
  非标签运行按设计跳过。打包阶段记录 `Packaged v0.0.0-edge.262: 36`，
  amd64 归档摘要校验 `OK`。两档真实 Chromium 均通过 6 个场景（默认
  `6 passed (58.9s)`、rootless `6 passed (1.5m)`），包含修复后的
  `e2e/tests/totp-panel.spec.js` 与既有登录节流等场景。

本地只执行 `gofmt`、`git diff --check`、`sh -n` 与 `node --check` 等静态
检查；编译、测试、竞态检测、构建、安装、真实 Chromium 与公开下载证据均
来自 GitHub Actions。

### 正式标签与公开产物

附注标签 `v2.53.0`（标签对象
`dac6d72c22a986c88c463d3a8b26f59258d667fa`）指向上述修复提交
`eb6850bdab1c38eb00bdb81315cac95f7d5c3c51`（其父提交为功能提交
`712483319cb98aac3532fdf8dc9a9bda56227612`）。

- [Test 53110491918](https://github.com/LegspCpd/lc/actions/runs/53110491918)
  三个作业全部成功：Dashboard（16:03:04–16:03:18）、Test（Linux amd64，
  16:03:20–16:04:13）与 Race/格式化/shell/浏览器测试语法
  （16:03:20–16:04:58）。
- [Build 53110491884](https://github.com/LegspCpd/lc/actions/runs/53110491884)
  于 16:03:01–16:04:07 完成，18 个作业全部成功（Dashboard
  16:03:03–16:03:17，Linux amd64 16:03:18–16:03:48）。
- [Acceptance and Release 53110605392](https://github.com/LegspCpd/lc/actions/runs/53110605392)
  一次运行即六个作业全部成功：

| 作业 | 北京时间 | 验证内容 |
| --- | --- | --- |
| Verify tests and stage artifacts | 16:04:15–16:05:37 | 核对测试、打包并校验暂存产物，`Packaged v2.53.0: 36`，`lc-linux-amd64.tar.gz: OK` |
| Default install + real Chromium acceptance | 16:05:39–16:07:41 | 默认安装与真实 Chromium，`6 passed (1.4m)` |
| Rootless user install + real Chromium acceptance | 16:05:39–16:08:13 | rootless 安装与真实 Chromium，`6 passed (1.3m)` |
| Publish tagged release assets | 16:08:20–16:09:08 | 创建公开 Release 并上传正式资产 |
| Download published Linux release and smoke-test install | 16:09:11–16:09:35 | 从公开 Release 安装、systemd 健康、自更新并清理 |
| Download published Linux release and smoke-test rootless install | 16:09:11–16:09:20 | 无 sudo 公开下载、校验、启动并卸载 |

两档安装验收日志中的暂存 `lc-linux-amd64.tar.gz` 摘要均为
`6acc960dcecb4e13b6de717b611c1d8cdc0043d8f89ccede66d58e916479ff53`，与
公开归档一致；默认安装作业日志记录
`lcd v2.53.0 (commit eb6850bdab1c38eb00bdb81315cac95f7d5c3c51, built 2027-01-01T08:03:28Z)`。
公开下载默认安装作业先由安装器装入 `v2.53.0`，日志确认
`lc is up to date (v2.53.0; checked v2.53.0)`，随后对以 `v2.6.0` 初始化的
隔离目录执行公开 Release 自更新，报告
`updated lc and lcd to v2.53.0; restart any running lcd service to use the new binaries`，
最终输出 `Verified published v2.53.0: pinned binaries, first install, systemd
startup, loopback auth boundary, health, idempotent redeploy and public-release
self-update.`；rootless 作业输出 `Verified published v2.53.0 without root:
public download, checksum, rootless startup, profile/version health, auth
boundary and cleanup.`。

公开 Release [lc v2.53.0](https://github.com/LegspCpd/lc/releases/tag/v2.53.0)
（ID `506260143`，node `RE_kwDOWlC9dM4eLOqv`）于北京时间 16:09:06 发布
（`published_at` `2027-01-01T08:09:06Z`），非草稿、非预发布；GitHub
`releases/latest` 此时返回 `v2.53.0`。API 报告 **36 个资产、272433061 字节**，
全部带 `sha256:` 摘要。已从公开 Release 下载全部 36 个文件到隔离目录独立
复算：本地 SHA-256 与 API `digest` 及大小逐项一致，36/36 无缺失、零不匹配；
`SHA256SUMS` 的 17 条归档记录和 17 个独立 `.sha256` 均与 API 摘要一致；
17 个归档均可读取，根目录与归档名匹配，每个都含 `lc`、`lcd`、Linux 的
`lc-user`、`LICENSE`、`README.md` 与 `docs/RELEASE_v2.53.0.md`，不含历史
`RELEASE_*.md`。各归档成员数为 **23–24 项**（`lc-linux-amd64.tar.gz` 为
24 项），全部不高于旧读取端的 64 项上限。作为定位值，公开
`lc-linux-amd64.tar.gz`（16738619 字节）SHA-256 是
`6acc960dcecb4e13b6de717b611c1d8cdc0043d8f89ccede66d58e916479ff53`，
`install.sh`（7862 字节）是
`55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`，
`SHA256SUMS`（1506 字节）是
`c51a73e2c86efca9fc2e184619001eb208db45528fd5ec179a1d5c944e2e0b88`。

这些证据确认本版一次性恢复码的生成、加盐键控摘要存储、原子消费、重新
生成与停用清理，前端恢复码登录与锁定保存视图，操作审计与登录结果脱敏，
回归、构建、两档安装与真实 Chromium、公开下载与自更新以及独立资产校验
通过。归档内 `docs/RELEASE_v2.53.0.md` 是发布时的版本，本节证据在发布后
回填；回填提交只改文档，不改变已发布的二进制或资产。恢复码与 TOTP 共享
同一套可选第二因子机制，默认关闭，内置主管理员保持纯口令，密钥与恢复码
摘要保存在权限 `0600` 的 `panel.json` 中且没有独立加密；这不是强制 MFA
策略，也不把面板变成可安全暴露到公网的服务。
