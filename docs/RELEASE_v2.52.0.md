# lc v2.52.0 — 命名运维账户默认关闭的可选 TOTP 两步验证

发布日期：2027-01-01。

本版为内嵌面板的命名 `admin`/`viewer` 运维账户增加**默认关闭、可选**的
RFC 6238 TOTP 第二登录因子，并在“运维账户”页提供登记、确认启用与关闭界面。
未启用 TOTP 的命名账户仍只需口令；内置主管理员始终只使用口令，不参与登记
或动态码校验。它不改变默认认证行为、RBAC 角色矩阵、LC-1 线协议、传输、
客户端 bundle 或数据面，也没有新增启动参数或环境变量。

## 面板行为与边界

- **算法**：固定 HMAC-SHA1、6 位数字、30 秒周期，接受当前时间步及前后各
  一步（±1 步时钟偏差）。输入接受首尾空白与空格分隔；新密钥由 CSPRNG 生成
  20 字节并以无填充 Base32 显示为 32 个字符。设置 URI 为
  `otpauth://totp/LC%20Relay:<账户名>?secret=…&issuer=LC%20Relay&algorithm=SHA1&digits=6&period=30`。
  面板只显示密钥与 URI 文本供复制，不生成二维码图片。
- **登记与确认**：`POST /api/operators/{id}/totp`（仅管理员）为未启用的命名
  账户生成待确认密钥，并在一次响应中返回 `secret` 与 `otpauth` URI；这是
  密钥唯一一次经 API 明文返回。再次调用会替换尚未确认的旧密钥；已启用账户
  返回 `409`。待确认密钥不改变登录要求、不撤销既有会话，也不出现在账户列表
  或审计中。`POST /api/operators/{id}/totp/confirm` 以
  `{"code":"123456"}` 校验待确认密钥，成功启用并把已用时间步归零，同时撤销
  该账户全部既有会话。确认本身不消耗动态码，因此同一窗口内首次登录仍可使用
  该码；无效码返回 `400`，无待确认密钥返回 `400`，已启用返回 `409`。取消
  登记不会删除待确认密钥；它留在 `panel.json` 直到再次登记覆盖、确认启用
  或账户被删除。
- **停用**：`DELETE /api/operators/{id}/totp`（仅管理员）在已启用时清除密钥
  与已用步、撤销该账户全部会话并返回 `204`，无需动态码；未启用（含仅有待
  确认密钥）返回 `409`。停用后该账户恢复仅口令登录；内置主管理员不受影响。
- **登录**：命名登录在原有 `{"username","password"}` 上可附带可选
  `"totp":"123456"`。先校验口令：错误口令、未知名称、停用或已删除账户仍
  返回同一 `401 {"error":"invalid credentials"}`，不泄露是否启用了 TOTP。
  仅当口令正确且该命名账户已启用 TOTP 时，缺失动态码返回
  `401 {"error":"verification code required","code":"totp_required"}`；格式
  错误、校验失败或重放返回
  `401 {"error":"invalid verification code","code":"invalid_totp"}`。`code`
  只供登录页显示独立中英文提示，不是认证凭据。内置主管理员路径忽略
  `totp` 字段，保持仅口令。
- **防重放与落盘**：每个已启用账户保存最高已接受时间步。登录成功时在创建
  会话与写登录结果审计**之前**先原子持久化该步；同一码或任何不高于已记录
  步的码随后被拒绝，重启后仍有效。因接受 ±1 步偏差，若使用“下一步”的码
  成功，较旧窗口的码在时钟追上之前也会被拒绝。校验成功但保存已用步失败时
  回滚内存值并返回 `500 {"error":"could not save two-factor state"}`，不建立
  会话、不写会话 Cookie；恢复磁盘后同一码可重试。若已用步已落盘而随后的
  会话创建或登录结果审计失败（`500`），已消耗的步不回滚（fail-closed），
  需等待下一窗口。
- **节流与审计**：缺失、错误或重放的 TOTP 与口令失败一样计入 `v2.51.0`
  默认关闭的可选每账户登录失败节流；开启时达到阈值或锁定期间的响应仍为
  `429` 与 `Retry-After`，锁定请求在校验动态码前即被拒绝且不消耗码。成功
  登记、确认、停用分别以 `operator.totp_begin`、`operator.totp_confirm`、
  `operator.totp_disable` 记入 `v2.26.0` 变更审计，仅含元数据与路径，绝不
  包含密钥、URI 或动态码；被拒绝的请求不记。登录结果继续进入 `v2.50.0`
  登录结果环，`401` 行不含角色或内部 `operator`。
- **存储与降级**：`panel.json` 的命名账户记录新增可省略字段
  `totp_secret`、`totp_enabled`、`totp_last_step`，状态版本仍为 `1`；旧文件
  缺省即关闭。TOTP 密钥与 Webhook 签名密钥同级，以明文保存在权限 `0600`
  的 `panel.json`，**没有独立加密**；主机管理员、数据目录读取者与备份可取得
  密钥。旧版 `lcd` 不识别这些字段，降级后会按仅口令接受已启用账户，并在
  下次保存状态时丢弃 TOTP 字段；需要保留时不要直接降级。
- **前端**：登录页在命名账户名非空时显示可选“动态验证码”输入框，区分
  “需要验证码”与“验证码无效”提示；用户名留空的内置主管理员登录不显示。
  “运维账户”页为已启用账户显示 `2FA` 徽章，行内锁形按钮打开两步验证对话框：
  未启用时可生成设置密钥、查看一次性密钥/URI、输入动态码并确认；已启用时
  显示启用状态与关闭按钮。修改自己的两步验证会撤销当前会话并回到登录页。
  操作审计页为三个新动作显示中英文标签。
- **边界**：这是命名运维账户的**可选** TOTP，不是强制 MFA 策略、恢复码、
  WebAuthn/通行密钥、短信/邮件验证码、OIDC/LDAP/SCIM、设备信任、风险自适应
  认证或 SSO。没有二维码图片、密钥托管、轮换提醒或自助找回；丢失验证器须由
  另一管理员关闭 TOTP 并轮换口令。持有管理员会话者可为任意命名账户登记
  （从而取得待确认密钥）或关闭 TOTP，内置主管理员口令始终可绕过命名账户的
  第二因子，因此它不防御主管理员口令泄露、管理员会话被盗、主机被控或离线
  读取 `panel.json`；TOTP 也不能抵御实时钓鱼或中继。它不保护 LC-1 客户端
  接入，不改变 `v2.24.0` 角色矩阵，也不把面板变成可安全暴露到公网的服务。

## 兼容与回退边界

- 默认关闭；旧 `panel.json`、启动脚本、环境文件、客户端 bundle、`lc://` /
  `lc1://` 链接与发布资产结构均不变，不需要迁移数据目录或重新生成身份。
  旧版 `lcd` 不认识新字段，会按仅口令接受已启用账户并可能丢弃字段；回退前
  应先由管理员关闭 TOTP，或接受第二因子失效。
- 未启用 TOTP 的命名账户与内置主管理员的登录请求/响应语义不变；RBAC 矩阵
  不变，viewer 调用 TOTP 管理接口返回 `403`。会话撤销、到期/改密/改角色
  行为保留；启用状态与密钥纳入服务端凭据验证器版本，确认与关闭显式撤销
  该账户全部会话。
- 关闭单个账户的 TOTP 用 `DELETE /api/operators/{id}/totp`；不存在全局开关
  或启动参数。该功能不扩展到 `lc fleet`、本地 SOCKS5、LC-1 数据面、自更新
  或 Webhook 事件。LC-REALITY、TUN、第三方订阅、ECH、XHTTP 与后量子证书等
  仍未实现。

## 代码范围与回归验证

- 后端新增 `internal/panel/totp.go`（RFC 6238 动态码、Base32、URI、存储状态
  转换与回滚、已用步消费）；修改 `internal/panel/state.go`（可省略的 TOTP
  字段）、`auth.go`（验证器版本绑定与存储校验）、`app.go`（时间源与三条
  路由）、`api.go`（命名登录第二因子、带 `code` 的认证错误、节流与落盘
  失败处理）、`operators_api.go`（三个管理处理器与脱敏 DTO）。
- 前端修改 `webui/src/types.ts`、`api.ts`、`main.tsx`、`Auth.tsx`、
  `Operators.tsx`、`Audit.tsx`、`i18n.ts`、`styles.css`，增加登录页动态码
  输入与提示、运维账户两步验证对话框、`2FA` 徽章、三个审计动作中英文标签。
- 新增 `internal/panel/totp_test.go`，托管 Go 测试覆盖：RFC 6238 标准向量
  与输入/格式校验、±1 步偏差、URI、存储状态机与坏盘回滚、登记/确认/停用
  生命周期、缺失/错误/重放拒绝、确认不消耗而登录消耗并持久化、重启后仍
  防重放、会话撤销、主管理员忽略 TOTP、列表与审计脱敏、与可选登录节流
  联动（锁定期正确码不消耗）、落盘失败不建会话。
- 新增 `e2e/tests/totp-panel.spec.js`，两档真实 Chromium 验收覆盖：创建
  命名账户、生成一次性密钥与 URI、错码确认提示、正确码确认启用与 `2FA`
  徽章、无码/错码/重放登录提示与无会话 Cookie、正确码登录、viewer 直接
  调用管理接口返回 `403`、下一窗口恢复、主管理员纯口令登录、对话框不
  泄露密钥、关闭 TOTP 后恢复仅口令登录、操作审计/登录结果/账户列表脱敏。
  重启后仍防重放由上述 Go 生命周期测试以重新加载数据目录的方式覆盖。
- 同步 `README.md`、`docs/DASHBOARD.md`、`docs/RBAC.md`、`docs/LC_VNEXT.md`
  与本发布说明。所有编译、测试、构建、真实安装与浏览器验收只在 GitHub
  Actions 执行；本地只做 `gofmt`、`git diff --check`、`sh -n` 与
  `node --check` 静态检查。

## 候选与正式证据

功能提交 `1ad571be8bc3b5dd35e80661010d985ec2ec175b`
（`feat(panel): add opt-in TOTP for named operators`）在 `main`
上的候选运行全部成功（以下时间为北京时间）：

- [Test 53068204516](https://github.com/LegspCpd/lc/actions/runs/53068204516)
  于 09:19:11–09:21:01 完成，三个作业成功：Dashboard（typecheck + Vite，
  09:19:11–09:19:23）、Test（Linux amd64，09:19:25–09:20:19）与
  Race/格式化/shell/浏览器测试语法（09:19:25–09:21:01）；常规测试与竞态
  作业编译并运行全部既有 Go 测试及新增 `internal/panel/totp_test.go`。
- [Build 53068204530](https://github.com/LegspCpd/lc/actions/runs/53068204530)
  于 09:19:11–09:20:15 完成，18 个作业全部成功（Dashboard 09:19:11–09:19:23，
  Linux amd64 09:19:25–09:19:54）。
- [Acceptance and Release 53068337183](https://github.com/LegspCpd/lc/actions/runs/53068337183)
  于 09:20:18–09:24:07 完成暂存产物核验与默认/rootless 两档真实 Chromium
  验收，三个适用作业成功；发布与两档公开下载冒烟共三个作业因 `main`
  非标签运行按设计跳过。打包阶段记录 `Packaged v0.0.0-edge.258: 36`，
  amd64 归档摘要校验 `OK`。两档真实 Chromium 均通过 6 个场景（默认
  `6 passed (1.0m)`、rootless `6 passed (1.4m)`），包含新增
  `e2e/tests/totp-panel.spec.js` 的命名账户 TOTP 全流程与既有登录节流等场景。

本地只执行 `gofmt`、`git diff --check`、`sh -n` 与 `node --check` 等静态
检查；编译、测试、竞态检测、构建、安装、真实 Chromium 与公开下载证据均
来自 GitHub Actions。

### 正式标签与公开产物

附注标签 `v2.52.0`（标签对象
`19599e66a35c5f9cb2e3628b18fccc6cc21c1906`）指向上述提交
`1ad571be8bc3b5dd35e80661010d985ec2ec175b`。

- [Test 53068925603](https://github.com/LegspCpd/lc/actions/runs/53068925603)
  三个作业全部成功：Dashboard（09:25:22–09:25:34）、Linux amd64 测试
  （09:25:36–09:26:36）与 Race/格式化/shell/浏览器测试语法
  （09:25:36–09:27:16）。
- [Build 53068925624](https://github.com/LegspCpd/lc/actions/runs/53068925624)
  于 09:25:22–09:26:32 完成，18 个作业全部成功（Dashboard
  09:25:22–09:25:33，Linux amd64 09:25:39–09:26:13）。
- [Acceptance and Release 53069065267](https://github.com/LegspCpd/lc/actions/runs/53069065267)
  的标签运行共尝试 3 次。attempt 1 的暂存核验（09:26:37–09:28:01）与
  rootless 验收（09:28:03–09:29:36）成功，但 `Default install + real Chromium
  acceptance` 在 09:28:04–09:29:22 失败：`lc deploy: service did not become
  healthy at http://127.0.0.1:2095/api/health`，日志显示
  `lcd: server stopped: listen tcp :443: bind: address already in use`，
  `ss` 显示 `LISTEN 127.0.0.2:443 users:(("outbound-proxy",pid=1775,fd=4))`，
  即 GitHub runner 环境自带的 outbound-proxy 占用 443，并非本版代码缺陷；
  发布与公开下载作业随之跳过。attempt 2 重跑后暂存核验
  （09:35:29–09:36:14）与 rootless 验收（09:36:17–09:39:08）成功，默认
  安装在 09:36:17–09:37:56 因同一 `bind: address already in use`
  （outbound-proxy pid=1809）再次失败，发布与公开下载仍跳过。
  attempt 3 重跑后六个作业全部成功：

| 作业 | 北京时间 | 验证内容 |
| --- | --- | --- |
| Verify tests and stage artifacts | 09:41:27–09:42:01 | 核对测试、打包并校验暂存产物，`Packaged v2.52.0: 36`，`lc-linux-amd64.tar.gz: OK` |
| Rootless user install + real Chromium acceptance | 09:42:03–09:44:07 | rootless 安装与真实 Chromium，`6 passed (1.4m)` |
| Default install + real Chromium acceptance | 09:42:03–09:44:07 | 默认安装与真实 Chromium，`6 passed (1.2m)` |
| Publish tagged release assets | 09:44:13–09:44:58 | 创建公开 Release 并上传正式资产 |
| Download published Linux release and smoke-test install | 09:45:00–09:45:22 | 从公开 Release 安装、systemd 健康、自更新并清理 |
| Download published Linux release and smoke-test rootless install | 09:45:00–09:45:12 | 无 sudo 公开下载、校验、启动并卸载 |

两档安装验收日志中的暂存 `lc-linux-amd64.tar.gz` 摘要均为
`b0aeacb67de6bd5edae0df21a644007d30d26e33336d1372907cf09969713673`，与
公开归档一致。公开下载默认安装作业先由安装器装入 `v2.52.0`，日志确认
`lc is up to date (v2.52.0; checked v2.52.0)`，随后对以 `v2.6.0` 初始化的
隔离目录执行公开 Release 自更新，报告
`updated lc and lcd to v2.52.0; restart any running lcd service to use the new binaries`，
最终输出 `Verified published v2.52.0: pinned binaries, first install, systemd
startup, loopback auth boundary, health, idempotent redeploy and public-release
self-update.`；rootless 作业输出 `Verified published v2.52.0 without root:
public download, checksum, rootless startup, profile/version health, auth
boundary and cleanup.`。

公开 Release [lc v2.52.0](https://github.com/LegspCpd/lc/releases/tag/v2.52.0)
（ID `506022620`，node `RE_kwDOWlC9dM4eKUrc`）于北京时间 09:44:55 发布
（`published_at` `2027-01-01T01:44:55Z`），非草稿、非预发布；GitHub
`releases/latest` 此时返回 `v2.52.0`。API 报告 **36 个资产、272168265 字节**，
全部带 `sha256:` 摘要。已从公开 Release 下载全部 36 个文件到隔离目录独立
复算：本地 SHA-256 与 API `digest` 及大小逐项一致，36/36 无缺失、零不匹配；
`SHA256SUMS` 的 17 条归档记录和 17 个独立 `.sha256` 均与 API 摘要一致；
17 个归档均可读取，根目录与归档名匹配，每个都含 `lc`、`lcd`、Linux 的
`lc-user`、`LICENSE`、`README.md` 与 `docs/RELEASE_v2.52.0.md`，不含历史
`RELEASE_*.md`。各归档成员数为 **23–24 项**（`lc-linux-amd64.tar.gz` 为
24 项），全部不高于旧读取端的 64 项上限。作为定位值，公开
`lc-linux-amd64.tar.gz`（16723166 字节）SHA-256 是
`b0aeacb67de6bd5edae0df21a644007d30d26e33336d1372907cf09969713673`，
`install.sh`（7862 字节）是
`55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`，
`SHA256SUMS`（1506 字节）是
`34605f717eb0963ed9162709fb8608303170a6eb18d47c0191e524a98cfa5e26`。

这些证据确认本版命名账户可选 TOTP 的后端状态机与防重放、前端登录与
账户管理、操作审计与登录结果脱敏、回归、构建、两档安装与真实 Chromium、
公开下载与自更新以及独立资产校验通过。归档内 `docs/RELEASE_v2.52.0.md`
是发布时的版本，本节证据在发布后回填；回填提交只改文档，不改变已发布的
二进制或资产。TOTP 默认关闭，内置主管理员保持纯口令，密钥以明文保存在
权限 `0600` 的 `panel.json` 中且没有独立加密；这是命名运维账户的可选
第二因子，不是强制 MFA 策略，也不把面板变成可安全暴露到公网的服务。
