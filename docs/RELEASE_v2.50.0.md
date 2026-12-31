# lc v2.50.0 — 面板管理员登录结果的有界审计与只读视图

发布日期：2027-01-01。

本版为内嵌面板管理员的**登录成功与失败**新增独立的实验性有界元数据环，并在
“操作审计”页增加只读的“管理员登录结果”区块。此前 `v2.26.0`/`v2.27.0` 的
变更审计只记录实际成功的配置变更，明确不覆盖登录/登出或失败请求；本版补上
认证结果的可见性，但不把它包装成完整账号历史、入侵检测、告警、限速、锁定、
MFA、防篡改存证或合规审计系统。它不改变任何认证决定、角色权限、客户端、
LC-1 线协议、传输、配置字段默认值或数据面。

## 面板行为与边界

- 新增 `GET /api/auth-audit`，仅内置主管理员与命名 `admin` 可读：匿名或无效
  会话返回 `401`，命名 `viewer` 返回 `403`。响应为
  `{"events":[…],"capacity":128,"total_recorded":N}`，`events` 最新在前，
  空环为 `[]`，`total_recorded` 是本环最后分配的序号高水位，不是当前条数、
  登录请求总数或在线会话数。没有独立“审计员”角色、筛选、分页、导出、清空
  或删除接口。
- `POST /api/auth/login` 的成功与失败均记录：环内 `sequence`、UTC
  `timestamp`、`outcome`（`success`/`failure`）、尝试的规范显示名 `name`、
  命名账户成功时的内部 `operator` 与 `role`、固定
  `method: "POST"`/`path: "/api/auth/login"`、原 `status`。命名账户成功
  `200`；错误口令、未知账户、停用账户等失败 `401`。命名失败尝试名经去首尾
  空白及与登录一致的 ASCII 大小写不敏感规范形式；非法/超长输入回退为去除
  首尾空白、至多 64 个 Unicode 字符、控制字符替换为空格的文本，空名记为
  `(unnamed account)`。失败记录不带 `operator`/角色，不揭示账户是否存在。
  内置主管理员成功/失败名均为 `Primary administrator`，成功角色 `admin`、
  不含 `operator`。`POST /api/setup`、`POST /api/auth/logout`、已认证 `GET`、
  过期无效会话与其它路由不产生记录；没有独立失败限速或告警。
- 每次成功登录先创建内存会话再追加登录结果；若落盘失败，立即撤销刚创建的
  会话，返回
  `500 {"error":"sign-in audit record could not be saved"}`，不写会话 Cookie。
  失败路径的附记尽力而为并忽略其错误，错误口令仍返回 `401`、不建会话；
  因此磁盘故障时失败记录可能缺失，不能把成功记录的缺失当作登录从未成功。
- 登录环保存在原 `panel.json` 的独立 `auth_audit` 与
  `auth_audit_last_sequence` 字段，容量 **128**，超过淘汰最旧事件；序号成功
  写盘时自增、不因淘汰回绕；旧文件无需迁移，重载保留并取高水位最大值。
  追加失败回滚内存事件与高水位。它与操作变更审计各自排序、截尾，共享同一
  持久化文件但不共享事务。记录不含口令、验证器、Cookie、会话票证、请求体、
  客户端种子、服务器密钥或 Webhook 密钥，也不记录来源 IP、User-Agent、
  反代头或耗时；尝试名可能由匿名调用者控制，应按不可信文本渲染。
- 仪表盘“操作审计”页进入时并行读取 `GET /api/audit` 与
  `GET /api/auth-audit`，沿用刷新按钮与页面可见时每 15 秒轮询。新增只读
  `[data-auth-audit-section="sign-ins"]` 区块（“管理员登录结果” /
  “Administrator sign-in outcomes”），显示累计、当前保留、容量 128；有记录
  时按服务端最新在前顺序列序号、本地时间、结果（Succeeded/Failed 徽标）、
  尝试账户与成功内部 ID 短形式、角色、原始 `POST`/状态/路径。失败行角色显示
  “—”。页面没有为此新增编辑、清空、导出或分页控件；所有名称与状态作为
  React 文本显示，不当作可信 HTML。

## 兼容与回退边界

- 旧 `panel.json` 无新字段时按空环加载；新字段随既有原子替换写入，旧版本
  面板读取未知字段的策略以既有持久化行为为准。本版不改变 `stateVersion`、
  配置字段名、默认值、客户端 bundle、`lc://`/`lc1://` 链接或发布资产结构。
- 现有认证、Argon2id、命名账户、角色矩阵、会话 Cookie、登出、到期/轮换撤销
  与既有 `/api/audit` 语义不变；登录结果不参与认证、授权、锁定或业务回滚。
  它不扩展到 `lc fleet`、本地 SOCKS5、LC-1 数据面、自更新或 Webhook 事件。
- 可被匿名失败登录填满而淘汰旧条目；主机管理员、备份恢复或替换旧文件可
  删除或伪造记录，没有签名、外部锚定、只增存储或远程复制。它不提供登录
  限速、验证码、MFA、账号锁定、实时告警、独立渗透评估或真实公网抗攻击
  证明。LC-REALITY、TUN、第三方订阅、ECH、XHTTP 与后量子证书等仍未实现。

## 代码范围与回归验证

- 后端新增 `internal/panel/auth_audit.go`（128 条独立环、高水位、归一化
  尝试名、追加回滚与历史读取），`state.go` 持久化并在快照复制，`app.go`
  注册受 `a.auth` 保护的 `GET /api/auth-audit`，`api.go` 在主管理员与命名
  账户登录路径记录成功/失败，成功路径落盘失败会撤销新会话。
- 前端修改 `webui/src/types.ts`、`api.ts`、`Audit.tsx`、`i18n.ts`（英文/
  简体中文成对文案）、`styles.css`（新 `.auth-audit-*` 样式及窄屏规则，
  不占用既有 `.audit-*` 选择器）；`e2e/tests/panel.spec.js` 扩展真实
  Chromium 流程的 API 权限、只读控件、累计/保留/容量、最新在前、成功/失败
  徽标、角色、内部 ID 短形式、原请求元数据、无口令泄漏及已有变更审计断言。
- 新增 `internal/panel/auth_audit_test.go`，Linux Go 测试覆盖：容量有界、
  单调/高水位、UTC、倒序、与变更审计隔离、快照无别名、重开持久化；追加
  写失败回滚；不可信尝试名长度与控制字符归一；真实 HTTP 登录成功/失败、
  `401`/`403` 权限、口令不泄漏、登出不记录、变更审计仍只含成功变更；
  成功结果无法落盘时 `500`、无 `Set-Cookie`/令牌且内存会话已撤销。
- 文档同步：`README.md`、`docs/DASHBOARD.md`、`docs/RBAC.md`、
  `docs/LC_VNEXT.md` 与本发布说明。所有编译、测试、构建、真实安装与浏览器
  验收只在 GitHub Actions 执行；本地只做 `gofmt`、`git diff --check` 与
  `node --check` 静态检查。

## 候选与正式证据

功能提交 `7f9e1c40a3c8ab89dca37e06238d7230809db9ce` 在 `main` 上的候选运行
[Test 53012411300](https://github.com/LegspCpd/lc/actions/runs/53012411300)
3/3 成功、
[Build 53012411296](https://github.com/LegspCpd/lc/actions/runs/53012411296)
18/18 成功；非标签验收
[Acceptance 53012577266](https://github.com/LegspCpd/lc/actions/runs/53012577266)
的暂存产物核验及默认/rootless 两档真实 Chromium 共三个适用作业成功，发布与
公开下载冒烟作业按事件设计跳过。

在该提交上创建并推送附注标签 `v2.50.0`（标签对象
`4d15c6419006813c8942fca37a2d4f72c81b790b`）。正式
[Test 53013216800](https://github.com/LegspCpd/lc/actions/runs/53013216800)
与 [Build 53013216808](https://github.com/LegspCpd/lc/actions/runs/53013216808)
成功；正式验收
[Acceptance and Release 53013404123](https://github.com/LegspCpd/lc/actions/runs/53013404123)
**整体失败**：六个作业中 `Verify tests and stage artifacts`、
`Default install + real Chromium acceptance`、
`Rootless user install + real Chromium acceptance`、
`Publish tagged release assets` 与
`Download published Linux release and smoke-test rootless install` 成功，
仅 `Download published Linux release and smoke-test install`（作业
`164150541662`）在 `Install the actual GitHub Release with systemd and clean up`
失败（exit 1）。

### 正式标签与公开产物

发布作业已经创建公开的
[GitHub Release v2.50.0](https://github.com/LegspCpd/lc/releases/tag/v2.50.0)
（Release ID `505685795`，非草稿、非预发布，2026-12-31T18:06:57Z 发布，36 个
资产共 273787946 字节）。从公开 Release 下载到隔离目录的
`lc-linux-amd64.tar.gz`（16818465 字节）实测 SHA-256 为
`3df12bdf5d31d30268a40bae2028a76c8f3f182515c5adb63925347218736ba5`，与公开
`SHA256SUMS` 的同名条目一致；这里只记录该已下载文件的核对，不把未逐一下载的
其余资产记为已独立复算。

公开的默认安装、登录、systemd 健康检查与真实 Chromium 场景成功；失败发生在
随后对已安装的 `v2.50.0` 验证公开 Release 自更新时：脚本用公开的 `v2.6.0`
初始化隔离的目标目录，再由刚安装的 `v2.50.0` 二进制执行
`lc update -version v2.50.0 -force -bin-dir …`，该命令读取正式 Release
归档时报告 `lc: error: release archive has too many entries`。原因是本版公开的 Linux
amd64 归档实际含 65 个 tar 成员（2 个目录、`lc`/`lcd`/`lc-user` 3 个可执行
文件及 60 个普通文件，其中 `docs/*.md` 58 个、含 42 个历史
`RELEASE_*.md`），而 `internal/selfupdate/update.go` 的
`maxArchiveEntries` 仍为 64；随每版累积的发布说明终于越过旧上限。

因此 **`v2.50.0` 不计作通过完整正式验收的版本**；它的标签与公开资产作为
不可变历史保留，不撤销、不重写同标签。修复由维护补丁
[v2.50.1](RELEASE_v2.50.1.md) 交付：提高新读取端上限、为边界补单测，并让
打包脚本只装入当前版本说明且强制新归档不超过旧客户端可读的 64 项。
