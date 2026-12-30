# lc v2.32.0 — 认证探针的顺序控制面 RTT 采样

发布日期：2026-12-31。

本版给现有实验性 `lc probe` 增加默认单轮、可选多轮的控制面往返诊断。
每个节点仍只建立一条新的、相互认证的临时 LC-1 会话；多轮在**同一条**
已准入会话上依次发送带新随机 nonce 的加密 `PING`，核对对应的加密 `PONG`。
它不重新拨号、不打开代理目标流、不修改服务端应答，也不把控制面延迟当作
吞吐、丢包率、数据面健康、自动优选或完整网络质量证明。

## 命令、计时与报告

```sh
lc probe -config fleet.json -samples 5
lc probe -config fleet.json -node alpha -samples 10 -timeout 10s -json
```

`-samples N` 默认 `1`，允许 `1..10`。超出范围的整数在加载 fleet 配置或
占用拨号槽之前被拒绝。`-timeout` 仍默认 `5s`、允许 `100ms..30s`，现在是
每个节点的整次探针预算，覆盖建链、认证、第一轮和所有请求的采样；不是
每轮各给一个超时。

成功节点的原有 `latency_ms` 保持原口径：从拨号开始，经载体建立和双向认证，
到首个匹配的 `PONG` 为止，包含握手，**不是纯网络 RTT**。只有 `N > 1` 时，
额外报告：

- `rtt_ms`：按请求顺序排列的每轮往返毫秒数，每轮从写该轮 `PING` 前计时到
  收到并核对匹配的 `PONG`，不含拨号或握手；同一轮不会因超时重试而重复计数。
- `rtt_min_ms`、`rtt_max_ms`：上述已完成轮次的最小、最大毫秒数。
- `rtt_median_ms`：排序后的中位数；偶数轮为中间两值平均，因此可能是 `.5`。

每个原始时长独立向上取整到正整数毫秒，再计算中位数，故成功的亚毫秒轮次
不会显示为零。报告不提供标准差、分位数阈值、抖动保证或 SLA。JSON 顶层
多轮时增加 `samples`，成功节点才增加上述可选 RTT 字段；文本成功行追加
`samples=N rtt_ms=… rtt_min_ms=… rtt_median_ms=… rtt_max_ms=…`。
格式名仍是 `lc.probe.v1`；默认单轮文本和 JSON 形状不变。

多轮中任一轮出现超时、取消、断线、错误应答或写入失败，该节点失败，CLI
不输出已完成的部分 RTT 样本，也不继续该节点的剩余轮次；其他节点仍按既有
顺序处理，报告退出码仍由失败节点数决定。Go API `ProbeControl` 返回的错误
可附带已完成样本供调用方诊断，调用方不得将其视为成功。节点均通过也不代表
任何目标可达、吞吐达标或延迟低于某阈值。

## 实现、兼容与边界

- [探针核心](../internal/lc/probe.go)：
  `MaxProbeSamples = 10`、`ProbeControlResult` 和
  `(*Client).ProbeControl(ctx, samples)`。`ProbeHandshake(ctx)` 保留原签名，
  委托单轮调用并只返回第一回复耗时。临时会话仍不安装为共享代理会话，
  取消和 `Close` 中断等待；仍使用既有认证控制帧，不修改服务端、数据面或线协议。
- [CLI 报告与参数](../cmd/lc/probe.go)：可选顺序采样、取整后统计、稳定的
  单轮形状、失败节点不泄露部分样本。
- [Go 回归](../internal/lc/probe_test.go)与[报告/参数回归](../cmd/lc/probe_test.go)：
  五类回环载体上的真实认证十轮采样、非法计数、取整、奇偶中位数、单轮兼容
  和多轮形状。

`v2.32.0` 不新增吞吐或丢包测量、并发探测、定时调度、后台探测、阈值告警、
自动切换、会话热迁移、第三方测速协议或 UI。它不把 `lc` 描述为完整的
多协议或自动选路套件。命令语义、限制和人工核验步骤见
[PROBE.md](PROBE.md)，fleet 中的按需使用说明见 [FLEET.md](FLEET.md)。

## 自动化验证与正式发布

最终实现提交 `f547fa949befe9fb5e2e5e5f70dd52d453222dbc`（`f547fa9`）
通过以下候选和正式标签检查。本机仅做 `gofmt`、`git diff --check` 和静态
审阅，未用本机 Go/npm 替代托管构建；编译成功不表示每种平台或移动设备做过
真机运行。

[Release v2.32.0](https://github.com/LegspCpd/lc/releases/tag/v2.32.0) 于
`2026-12-30T17:37:18Z` 发布，非草稿、非预发布。annotated tag `v2.32.0`
的对象为 `355fcd5d118266c3fca1c875e89e1302ee214bdc`，指向最终提交。

| 流水线 | GitHub Actions API 实际结果 |
| --- | --- |
| [候选 main Test 52802248284](https://github.com/LegspCpd/lc/actions/runs/52802248284) | 成功，3/3，`17:28:01Z` 更新。 |
| [候选 main Build 52802248086](https://github.com/LegspCpd/lc/actions/runs/52802248086) | 成功，18/18，`17:27:36Z` 更新。 |
| [候选非标签 Acceptance 52802478219](https://github.com/LegspCpd/lc/actions/runs/52802478219) | 成功；暂存核对 `17:27:46Z–17:28:38Z`，默认安装真实 Chromium `17:28:41Z–17:30:27Z`，rootless 用户安装真实 Chromium `17:28:40Z–17:29:55Z`；三个发布/公开下载作业按非标签预期跳过。 |
| [正式 tag Test 52803154485](https://github.com/LegspCpd/lc/actions/runs/52803154485) | 成功，3/3，`17:33:57Z` 更新。 |
| [正式 tag Build 52803154508](https://github.com/LegspCpd/lc/actions/runs/52803154508) | 成功，18/18，`17:33:11Z` 更新。 |
| [正式 Acceptance and Release 52803446294](https://github.com/LegspCpd/lc/actions/runs/52803446294) | 成功，6/6，`17:37:44Z` 更新；正式两档真实浏览器、发布和公开下载冒烟见下。 |

18 个构建目标为 Dashboard、13 个 Linux 和 4 个 Android Go 目标。新增探针
回归在托管 Test 中执行：五类回环载体各做一次真实认证临时会话的十轮采样，
并检查非法计数、取整、奇偶中位数、默认单轮报告形状及失败结果不泄露部分
样本。两档真实 Chromium 验收继续覆盖既有面板与安装路径；本版不改 UI 或
服务端协议，没有新增浏览器交互场景。

| 正式运行作业 | 完成区间（UTC）与结果 |
| --- | --- |
| Verify tests and stage artifacts | `17:33:20Z–17:34:39Z`，成功。 |
| Default install + real Chromium acceptance | `17:34:42Z–17:36:37Z`，成功。 |
| Rootless user install + real Chromium acceptance | `17:34:42Z–17:36:17Z`，成功。 |
| Publish tagged release assets | `17:36:44Z–17:37:20Z`，成功。 |
| Download published Linux release and smoke-test rootless install | `17:37:22Z–17:37:29Z`，成功。 |
| Download published Linux release and smoke-test install | `17:37:22Z–17:37:43Z`，成功。 |

发布后的两个 Linux 安装路径分别从公开 Release 下载并完成冒烟。这里的根用户
默认安装与非特权 rootless 安装是面板验收路径，不是提权或权限绕过。

### 公开资产核验

[Release API](https://api.github.com/repos/LegspCpd/lc/releases/tags/v2.32.0)
（release id `504294848`）列出 **36 个公开资产**，均 `uploaded`，合计
`266,255,166` 字节：17 个 Linux/Android `.tar.gz` 及 17 个对应的独立
`.sha256`，加 `install.sh` `7,862` 字节和 `SHA256SUMS` `1,506` 字节。
17 个归档最小的为 `lc-linux-mips64le.tar.gz`（`14,768,619` 字节），最大的
为 `lc-android-386.tar.gz`（`16,616,849` 字节）。

发布后实际下载全部 36 个文件至仓库外临时目录，以 SHA-256 逐文件对照 API 的
`digest`，并复核每个文件的大小；`SHA256SUMS` 中 17 个归档的条目均与实际
文件及 API 相符。结果为 API **36/36 一致**、合并清单 **17/17 一致**，
合计字节与 API 一致。`SHA256SUMS` 为
`00cee4d5151ffb30d830aebe5f4d78de38f7343a55d905ba6f895f00ba968b6d`，
`install.sh` 为
`55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`，
`lc-linux-amd64.tar.gz` 为
`141432d099e33b10166c9557f7a9b917e334bcfb87609e8d444b233aae302405`。
临时下载核验后已清理，标签及发布资产不改动。摘要相符不是独立安全审计或
长期防篡改存储证明。
