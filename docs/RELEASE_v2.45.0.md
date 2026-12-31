# lc v2.45.0 — 实验性原生 QUIC 数据报单擦除异或校验

发布日期：2026-12-31。

本版在 `v2.30.0` 起默认关闭的原生 QUIC 数据报分片上，增加默认关闭的
**单擦除异或校验帧 `LC1E`**。启用发送端对每条实际拆成多片的原生消息，
在全部 `LC1F` 数据片及其冗余副本之后发送一帧校验；启用接收端可在同一
消息迟到或丢失恰好一个数据片、其余所需分片与校验帧仍在其有界窗口内时，
补回该位置的载荷，再按原规则校验并拼回 `LC1D`。它不替代 QUIC 加密，
不提供确认、重传、无限恢复或额外到达保证，也不是通用纠删码或标准 FEC
互操作承诺。

## 启用方式与默认行为

只在手工维护的配置中设置 `transport`。下面是最小形状示例，阈值为示意：

```json
"transport": {
  "mode": "quic",
  "lc_quic_datagrams": true,
  "lc_quic_datagram_fragment_size": 1100,
  "lc_quic_datagram_fec": true
}
```

1. `lc_quic_datagrams: true`、`mode: "quic"` 与非零
   `lc_quic_datagram_fragment_size` 是前提；阈值为整数 `128..1200`。
   省略 `lc_quic_datagram_fec` 或设 `false` 保持旧线行为。
2. 发送端启用后，只有实际分片的原生应用消息会附加一帧 `LC1E`；
   未分片的小消息仍是单个原 `LC1D`。分片冗余、`LC1P` 填充和发送前延迟
   均独立配置，不要求同时启用或取相同阈值。校验仍在全部数据副本之后
   发送一次，填充若启用也会包裹校验帧；所有帧共享该消息原有的发送前等待。
3. 接收端只有自行启用该字段才识别并暂存 `LC1E`。两端应各自按需启用；
   只开一端不会协商或回退到另一端的期望。启用接收端仍处理未带校验的
   `LC1D`/`LC1F`，关闭端及旧端把未知校验帧丢弃。数据片与校验都受
   QUIC 外层保护，但帧本身没有新增签名或认证。
4. 当前没有面板复选框，默认客户端 bundle 也不携带手工设置。该档面向
   手工 `server.json`/`client.json`，两端配套配置后协调重启或让客户端
   载入自己的新配置。面板载入不展示该字段，下一次应用传输会重写传输对象
   并把未提供的 `lc_quic_datagram_fec` 归零；需要保留时不要从面板重存
   传输设置。旧版严格 JSON 解析会拒绝未知字段，回退前须从两端移除该字段
   或恢复为 `false` 并协调重启。

## 帧、恢复边界与资源开销

- `LC1E` 紧跟 16 字节大端头：magic（4）、非零消息号（8）、片数（2）、
  末片实际载荷长度（2），随后是有效数据片线上上限减 16 字节的异或载荷。
  无填充时若分片阈值 `F` 为 `128..1200`，载荷长 `C = F-16`；启用填充时
  每帧外层为定长 `F`，载荷长 `C = F-22`，且须 `F >= 134`。校验载荷是
  各 `LC1F` 去掉自身 16 字节头后、按 `C` 零补齐再逐字节异或的结果；
  末片实际长度显式保存，恢复末片时精确截回。完整格式见
  [PROTOCOL.md](PROTOCOL.md#74-原生-quic-数据报的单擦除异或校验v2450实验性)。
- 正常分片长度在构造校验前检查；校验帧的魔数、消息号、片数、长度字段、
  总长和有界载荷也在修改状态前校验。片数上限沿用 586，单条恢复后
  `LC1D` 仍不得超过 65,548 字节。恢复仅复制并异或内部载荷字节，不构造
  线上头，不跳过原有消息解码、认证或队列边界。
- 接收端沿用每个会话的 32 条未完成消息、五秒单调寿命、最早淘汰和
  256 条近期完成窗口。校验可先到、迟到或穿插到达；同项已有校验则忽略，
  片数不符则丢弃该项，非法帧不创建或修改状态。存在一个缺口且其余片与
  校验齐时补回并原序交付；若校验或至少两个数据片丢失、项已过期或被容量
  淘汰、消息号已从完成窗口淘汰，或者原消息本来就不能通过后续验证，本档
  不保证恢复或交付。没有多轮校验、按片请求或永久去重承诺。
- 启用发送端为每条分片消息多发送一帧：无填充增加 `C+16 = F` 字节，
  有填充增加 `F` 字节；接收端逐帧处理仍占用原有有界内存。校验帧会增加
  外层发送量、带宽开销和竞争，可能影响延迟和吞吐；它只试图抵抗限定窗口内
  的一个丢片，不能把多个丢包变成无误到达，也不是 Brutal、拥塞控制或
  公网抗丢包性能保证。

## 计量、兼容与审计边界

- 校验帧成功交给原生发送端点时按实际线上字节计入该 `quic` 载体记录发送量：
  无填充为 `F`，有填充也按完整 `LC1P` 的 `F` 计；冗余副本的既有计量不变。
  接收端在验证或恢复之前，对收到的每个 `LC1E`（或其 `LC1P` 外层）计入
  记录接收量；坏帧、重复帧、未能补足的残片以及恢复后仍被原规则拒绝的
  消息不算业务有效载荷。只有完整 `LC1D` 走原成功路径才计有效载荷；补回
  的缺口不重复计业务字节。服务端软配额、限速等继续针对有效载荷，不把
  外层校验当作对端实收或可靠记账。
- 这是 lc 自有应用层实验增量，不是新加密算法、前向纠错标准、原生对端
  互通、抗流量分析或抗主动探测试图。外层 QUIC/TLS、目标、包长、数量、
  方向、时序和可靠流仍可观察；默认关闭，不改变非 QUIC 载体、可靠流、
  SOCKS5 语义或其它传输。
- 没有为本档增加 Web 面板控件或专门浏览器流程。标签发布仍回归默认与
  rootless 安装的既有真实 Chromium 验收、公开下载和安装，但这些浏览器
  验收不证明手工启用逐消息单擦除恢复的链路；该功能由下面的 Linux Go
  单元、竞态和回环集成测试验证，不是独立协议互通或密码学审计。

## 代码范围与后续验证

- `internal/lc/transport.go` 增加默认关闭的 `lc_quic_datagram_fec` 配置及
  依赖校验；`client.go`、`server.go` 把会话配置快照传给连接。
  `internal/lc/quic_datagram_fec.go` 实现有界 `LC1E` 编解码和单缺恢复；
  `quic_datagram_fragment.go` 的每会话重组器支持乱序校验与一次缺口恢复，
  `quic_datagram.go` 的发送端按“数据片及副本全部之后一次校验”发送，
  `session.go` 保留接收端显式开关。没有服务端新接口、账号、通知、
  持久化文件或配置版本变更。
- `internal/lc/quic_datagram_fec_test.go` 覆盖零尾载荷下分别缺首/中/末片
  的恢复、校验迟到及重复、多个缺口后一个数据片到达仍只能单恢复、非法帧
  不建立或污染状态、接收端开关、发送端线序/帧数/阈值边界；
  `transport_integration_test.go` 在真实 QUIC 回环的 SOCKS5 UDP 路径中
  启用该档并验证恢复。本机只作 `gofmt` 与 `git diff --check` 等静态检查；
  所有 Go 编译、测试、竞态、类型检查、构建、安装和发布只在 GitHub Actions。

## 候选修订与正式证据

实现提交为 `c527ee4cd93976cfda4af0a24f38f18d586ee46d`（初始单擦除异或
校验实现）；其 Build 成功，但 Test 在新增单测中失败，Acceptance 因测试
依赖未通过。随后 `999c8fb49ce02aaf277591bb95da6e65dbb64da4` 修正恢复
路径对 `LC1F` 载荷的拼接方式，但 Test 仍报告恢复出的片多出 16 字节
（`quic_datagram_fec_test.go:70: missing frame 0: recovered 1058 bytes,
want 1042` 等）并连带其余恢复断言失败；
`f0b5e486a043ca5b64dcb94496a26fe8d92d6c3b` 把恢复结果改为仅保存载荷
字节，其 Test、Build 与 Acceptance 全部成功；
`bb6af5641e2793be5f86252f578ea1246c61b38e` 修正文档中的恢复片表示，
其 Test、Build 与 Acceptance 也全部成功。最终说明提交
`8bd507ccfd8e10264ee545e61afc61d6aec8afd6` 的 main
[Test #52927378320](https://github.com/LegspCpd/lc/actions/runs/52927378320)
3/3（北京时间 15:57:49–16:00:14）、
[Build #52927378200](https://github.com/LegspCpd/lc/actions/runs/52927378200)
18/18（15:57:49–15:58:53）；非标签
[Acceptance and Release #52927510010](https://github.com/LegspCpd/lc/actions/runs/52927510010)
（15:58:55–16:02:36）完成暂存以及默认/rootless 两条真实 Chromium 验收，
按设计跳过发布与公开下载作业，不能当作正式发布证据。所有编译、竞态、
测试、真实安装验收与构建只在 GitHub Actions 执行，本地仅做静态格式化与
差异检查。

### 正式标签与公开产物

附注标签 `v2.45.0`（对象 `6ee04438b31336e9d65aae10c43d5df054894f5d`）
指向上述 `8bd507c`。正式标签触发的
[Test #52927979096](https://github.com/LegspCpd/lc/actions/runs/52927979096)
于北京时间 16:02:25 开始、16:04:24 完成，三个作业全部成功：
Dashboard 类型检查/Vite（16:02:39–16:02:57）、Linux amd64
测试（16:03:04–16:03:54）以及 Race/格式化/shell/浏览器测试语法
（16:03:03–16:04:23）。
[Build #52927979053](https://github.com/LegspCpd/lc/actions/runs/52927979053)
于 16:02:25 开始、16:03:45 完成，18 个作业全部成功。

[Acceptance and Release #52928155964](https://github.com/LegspCpd/lc/actions/runs/52928155964)
首次自动运行（attempt 1）中暂存核对（16:03:55–16:05:04）与 rootless
真实 Chromium 验收（16:05:06–16:06:15，`4 passed (38.2s)`）成功，但默认
安装作业在共享 runner 遇到 `listen tcp :443: bind: address already in
use`（16:06:14 失败），发布与公开下载因依赖被跳过。随后对失败作业执行
`gh run rerun 52928155964 --failed`，同一提交的 attempt 2 于 19:17:55
完成，六个作业全部成功：

| 作业 | 北京时间 | 验证内容 |
| --- | --- | --- |
| Verify tests and stage artifacts | 16:03:55–16:05:04 | 核对测试结果并暂存发布制品（沿用 attempt 1） |
| Default install + real Chromium acceptance | 19:14:48–19:16:41 | 默认/root 安装与真实浏览器验收，`4 passed (39.8s)` |
| Rootless user install + real Chromium acceptance | 16:05:06–16:06:15 | 普通用户安装与真实浏览器验收，`4 passed (38.2s)`，日志确认安装、真实浏览器、重启生命周期与卸载无 root 级残留（沿用 attempt 1） |
| Publish tagged release assets | 19:16:47–19:17:28 | 发布正式标签资产 |
| Download published Linux release and smoke-test install | 19:17:31–19:17:55 | 下载公开 Linux 产物并实装、卸载 |
| Download published Linux release and smoke-test rootless install | 19:17:31–19:17:43 | 无 sudo 下载、安装并卸载 |

该环境瞬时端口冲突不是协议或应用失败，也没有通过放宽验收断言绕过。

公开 Release [lc v2.45.0](https://github.com/LegspCpd/lc/releases/tag/v2.45.0)
（ID `505265524`）于 19:17:26 发布，非草稿、非预发布。GitHub API 报告
**36 个资产、272756064 字节**：17 个 Linux/Android 目标压缩包、对应的
17 个独立 `.sha256`、总表 `SHA256SUMS` 与 `install.sh`，全部为已上传状态
且均带 SHA-256 摘要。本次另行从公开 Release 下载全部 36 个文件：17 个
压缩包的 SHA-256 与 `SHA256SUMS` 逐项匹配，17 个独立 `.sha256` 与总表
一致；再将每个本地文件的 SHA-256 与 GitHub API 的 `digest` 逐一比较，
36 项全部一致、零不匹配。作为定位值，公开 `lc-linux-amd64.tar.gz` 的
SHA-256 是
`1aced50e7e5b8ea515fdfe8e6f0c13a8b0b40d134d261887bc443c562f80068c`，
`install.sh` 是
`55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`，
`SHA256SUMS` 是
`4bdc654470971d53f3b0cf79a9340b0d6b40219210a5bc8ef1676ed3d575dbbd`。
这些证据确认测试、安装、公开下载与校验链通过；不改变上文实验范围和
手工配置档未被真实浏览器专门验收的边界。
