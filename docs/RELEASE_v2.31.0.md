# lc v2.31.0 — 默认关闭的外发 Webhook 可选 HMAC-SHA256 签名

发布日期：2026-12-30。

本版在默认关闭的生命周期通知上，增加同样默认关闭、仅管理员可配置的
HMAC-SHA256 请求签名。没有配置密钥的请求与旧版相同；启用签名不改变通知 URL、
出站过滤、JSON 事件、尽力投递模型或已有管理面认证与授权。它是接收端可选的
**来源完整性和密钥持有者认证**手段，不是加密、重放防护、第三方 Webhook
互操作承诺或完整自动化安全套件。

## 配置、签名与兼容

管理 API 在既有 `PUT /api/notifications` 上增加 `signing_secret`，或单独
`{"clear_signing_secret":true}`。密钥去除首尾空白后须为 32–256 字节合法
UTF-8，内容不含 Unicode 控制字符；API 返回和审计只报告 `signature_configured`，
不提供读取接口。配置与现有通知设置一起持久化到 `panel.json`（含通知 URL
的既有文件权限边界，无独立加密），写失败保留旧内存配置。替换密钥或 URL 不会
重置进程累计计数；单独清除密钥保留 URL 与开关，清除 URL 则同时移除密钥。

配置密钥后，每次投递尝试携带：

- `X-LC-Timestamp`：每次签名时取的 UTC Unix 秒十进制值；
- `X-LC-Signature`：`v1=` 加小写十六进制的
  `HMAC-SHA256(signing_secret, ASCII(timestamp) + "." + 原始 JSON 请求体字节)`。

同一任务重试沿用原事件 ID 和原始正文，但可以重新签名。接收端应限制时间窗、
按自己的策略处理重放和去重，并使用原始请求体、常量时间比较，不把无关标头
纳入待签名串。时间戳不保证接收端只能接受该时刻以后的投递。

任务被接受时固定目标和密钥快照。切换密钥或清除签名只允许接收新配置入队的
任务，未开始的旧任务丢弃；已发出的单个请求不在切换时取消，可能自然完成。
发送失败的重试仍属于已经接受的任务。此规则不把两个不同目标之间切换描述成
取消在飞请求，也不提供送达确认或跨操作事务。

完整字段、API 和限制见 [DASHBOARD.md](DASHBOARD.md#生命周期-webhookv280v2310-可选-hmac-sha256-签名)。
Webhook URL 仍只接受经过公网目的地校验的 HTTPS，不跟随重定向，不提供代理
回退或接收端回执。未配置密钥没有发送方认证；轮换没有通知协议、两侧自动切换
或密钥托管。旧客户端、旧配置、协议、传输与客户端 bundle 不变。

## 实现与验收范围

- [Webhook 服务](../internal/notify/dispatcher.go)、
  [密钥持久化](../internal/panel/state.go)、[管理 API](../internal/panel/notifications_api.go)：
  签名、只写密钥、不泄露状态与
  目标/密钥变更的任务接受规则。
- [面板通知表单](../webui/src/NotificationsPanel.tsx)、[双语文本](../webui/src/i18n.ts)：
  写密钥、保留已有密钥、清除密钥与是否配置的展示。
- [Go 回归](../internal/notify/dispatcher_test.go)、[管理 API 回归](../internal/panel/notifications_api_test.go)、
  [真实浏览器验收](../e2e/tests/panel.spec.js)：
  签名头和正文、重试与轮换场景、面板读写与敏感值不回显。测试覆盖是样本级
  验证，不是通用重放或第三方兼容性验证。

## 自动化验证与正式发布

最终实现提交 `72ac829be5f87342bb0d3508d46a05fc50485aa5`（`72ac829`）通过以下
候选和正式标签检查。`eab0d2f`、`219bb83` 是开发过程中的提交，不作为最终候选。
`72ac829` 修正轮换回归测试自身的排程依赖，使在飞任务、已入队的旧任务与
新密钥任务各有明确归属；没有为此改变正式线上格式。

[Release v2.31.0](https://github.com/LegspCpd/lc/releases/tag/v2.31.0) 于
`2026-12-30T16:46:56Z` 发布，非草稿、非预发布。annotated tag `v2.31.0`
的对象为 `0af5559863f2638f474ea915d4e13c2310a8dcc6`，指向最终提交。

| 流水线 | GitHub Actions API 实际结果 |
| --- | --- |
| [候选 main Test 52793730187](https://github.com/LegspCpd/lc/actions/runs/52793730187) | 成功，3/3，`16:40:44Z` 更新。 |
| [候选 main Build 52793730448](https://github.com/LegspCpd/lc/actions/runs/52793730448) | 成功，18/18，`16:40:34Z` 更新。 |
| [候选非标签 Acceptance 52794002118](https://github.com/LegspCpd/lc/actions/runs/52794002118) | 成功；暂存核对 `16:40:41Z–16:41:15Z`，默认真实 Chromium `16:41:17Z–16:42:41Z`，rootless 真实 Chromium `16:41:17Z–16:42:51Z`；发布和公开下载三项按非标签预期跳过。 |
| [正式 tag Test 52794191194](https://github.com/LegspCpd/lc/actions/runs/52794191194) | 成功，3/3，`16:43:55Z` 更新。 |
| [正式 tag Build 52794191334](https://github.com/LegspCpd/lc/actions/runs/52794191334) | 成功，18/18，`16:43:20Z` 更新。 |
| [正式 Acceptance and Release 52794497358](https://github.com/LegspCpd/lc/actions/runs/52794497358) | 成功，6/6，`16:47:21Z` 更新；正式两档真实浏览器、发布和公开下载冒烟见下。 |

18 个构建目标为 Dashboard、13 个 Linux 和 4 个 Android Go 目标。本机只做
`gofmt`、`git diff --check` 和静态审阅，未用本机 Go/npm 替代托管构建。编译
成功不表示每种平台或移动设备做过真机运行。

| 正式运行作业 | 完成区间（UTC）与结果 |
| --- | --- |
| Verify tests and stage artifacts | `16:43:30Z–16:44:38Z`，成功。 |
| Default install + real Chromium acceptance | `16:44:40Z–16:46:10Z`，成功。 |
| Rootless user install + real Chromium acceptance | `16:44:40Z–16:46:07Z`，成功。 |
| Publish tagged release assets | `16:46:15Z–16:46:58Z`，成功。 |
| Download published Linux release and smoke-test rootless install | `16:47:00Z–16:47:07Z`，成功。 |
| Download published Linux release and smoke-test install | `16:47:00Z–16:47:21Z`，成功。 |

两档真实 Chromium 均操作通知配置界面，覆盖只写密钥的保存、重载后是否配置、
清除和移除目标；原生后端回归检验签名、输入约束与密钥生命周期。发布后的两个 Linux
安装路径分别从公开 Release 下载并完成冒烟。这里的根用户默认安装与非特权
rootless 安装是面板验收路径，不是提权或权限绕过。

### 公开资产核验

[Release API](https://api.github.com/repos/LegspCpd/lc/releases/tags/v2.31.0)
（release id `504224870`）列出 **36 个公开资产**，均 `uploaded`，合计
`266,071,883` 字节：17 个 Linux/Android `.tar.gz` 及 17 个对应的独立
`.sha256`，加 `install.sh` `7,862` 字节和 `SHA256SUMS` `1,506` 字节。
17 个归档最小的为 `lc-linux-mips64le.tar.gz`（`14,759,386` 字节），最大的为
`lc-android-386.tar.gz`（`16,607,335` 字节）。

发布后实际下载全部 36 个文件至仓库外临时目录，以 SHA-256 逐文件对照 API 的
`digest`，并复核每个文件的大小；`SHA256SUMS` 中 17 个归档的条目均与实际文件
及 API 相符。结果为 API **36/36 一致**、合并清单 **17/17 一致**，合计字节与
API 一致。`SHA256SUMS` 为
`4143c570b896c93e9b16f56ead152a545250a5b7a95a5973ebddbb940889a5da`，
`install.sh` 为
`55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`，
`lc-linux-amd64.tar.gz` 为
`a3f8e58af5fcabfdf79e8cfcd9609307b198980bb751b4a7649e3ff8e8405794`。
临时下载核验后已清理，标签及发布资产不改动。摘要相符不是独立安全审计或
长期防篡改存储证明。

### 收尾文档 HEAD 回归

新增本发布说明的首笔文档提交 `a43540d71886b05f430955a059ef6294b916da0d`
（`a43540d`，只新增本文件）也经过托管流水线复核：

- [文档 HEAD Test 52797696331](https://github.com/LegspCpd/lc/actions/runs/52797696331)：
  成功，3/3，`2026-12-30T17:03:04Z` 更新。
- [文档 HEAD Build 52797697016](https://github.com/LegspCpd/lc/actions/runs/52797697016)：
  成功，18/18，`2026-12-30T17:02:32Z` 更新。
- [文档 HEAD 非标签 Acceptance 52797944603](https://github.com/LegspCpd/lc/actions/runs/52797944603)：
  成功，`2026-12-30T17:05:50Z` 更新。暂存核对 `17:02:43Z–17:03:46Z`、
  默认安装真实 Chromium `17:03:48Z–17:05:16Z`、rootless 用户安装真实
  Chromium `17:03:49Z–17:05:49Z` 均成功；三个发布/公开下载作业按非标签预期
  跳过。这次运行只补充文档回归证据，不重新发布、不替换标签或公开资产。
