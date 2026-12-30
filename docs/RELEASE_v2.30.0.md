# lc v2.30.0 — 实验性原生 QUIC 数据报应用层分片与有界重组

发布日期：2026-12-30。

本版在默认关闭的原生 QUIC 数据报上，再增加一项默认关闭、由两端显式选择的应用层分片能力。它把较大的 lc 原生数据报拆成多个 `LC1F` 分片，再在接收端按会话拼回 `LC1D`。原有传输、端口、认证、依赖、默认策略和配置格式不变；未设置新字段时走原路径。`LC1F` 是 lc 自有的不可靠数据报分片格式，不是 Gecko 线协议，不提供重传、确认、拥塞控制或抗探测证明，也不是新的安全边界。

## 配置与兼容

新字段是 `transport.lc_quic_datagram_fragment_size`，默认 `0` 表示关闭。非零值只允许整数 `128..1200`（含两端），并且必须同时满足 QUIC 载体、已启用原生数据报。示例仅说明字段，不是部署配置：

```json
"transport": {
  "mode": "quic",
  "path": "/lc/v1/quic",
  "fingerprint": "golang",
  "lc_quic_datagrams": true,
  "lc_quic_datagram_fragment_size": 512
}
```

- 关闭时不为大消息自动分片，也不接收 `LC1F`；小消息与非零档时一样保留原生 `LC1D` 路径。
- 分片需要两端均升级并配置。阈值不在线上协商：发送端按自己的阈值拆分，接收端只在自己的原生读循环初始化后识别 `LC1F`。对端关闭分片或仍是旧二进制时，`LC1F` 会被当作不认识的数据报丢弃，不承诺降级。
- 非零档在创建并完成认证的新会话时固定；已有连接继续原路径。修改配置后须新建连接或由客户端重连并重新获取 bundle。退回非分片模式时，已发出的分片不会被旧路径自动拼合。

## 线上格式与有界重组

现有 `LC1D` 逻辑载荷上限不变：编码后的原生数据报最多 `65,536 + 12 = 65,548` 字节。发送端仅在阈值非零且整条 `LC1D` 的线上长度严格大于阈值时拆分。每个分片是独立的 RFC 9221 不可靠数据报，线上至多等于该阈值：

```text
magic "LC1F" (4, uint32 0x4c433146)
|| message_id (uint64 大端)
|| index (uint16 大端)
|| count (uint16 大端)
|| fragment_bytes
```

头固定 16 字节；分块长度为 `阈值 - 16`，按原始 `LC1D` 顺序切分，每片至少包含有效载荷。消息号为该连接逐条发送递增值，从不发送零；`count` 为 `2..586`，586 是由最大逻辑长度和最小线上阈值 128 得出的分片数上限。片头按上述结构编码，接收不依赖到达顺序。

接收端在每个 `Session` 的原生读循环内独占一个重组器，不跨会话共享：

- 只缓存 `message_id` 非零、片数 `2..586`、索引小于片数、每片载荷非空且不超过 `1200 - 16 = 1184` 字节的分片；零号消息、越界片数或索引、重复索引、改变同一消息片数的冲突后续片、空片载荷均不推进重组。冲突片会删除已有不完整记录。
- 最多同时保留 32 条未完成消息。满时插入新消息前淘汰创建最早的一条；已有记录不因新片到来而延寿。寿命从首次建立记录起算五秒，用本地单调时钟判断，不续期。过期项在每个新分片到来时先清理；没有后续分片时，只在会话释放时一并释放。
- 同一消息号只接受一份索引数据。收齐后按索引顺序连接，总长必须不超过 `65,548` 字节，才交给原 `decodeNativeDatagram` 和关联分派。丢弃、损坏、不完整或超限的消息不变成可靠的流数据，也不关闭控制会话。

任一分片丢失，整条消息就不能完成；先到的其余片只占用上述有界槽位直至回收。若某片遇到 `quic.DatagramTooLargeError`，发送端将其作为该不可靠消息的一次丢弃，返回 `sent=false, err=nil`；此前可能有分片已经入队，接收端永远收不齐，最后按寿命/容量规则丢弃。其它发送错误仍返回错误。这里没有 `LC1F` 确认、选择性重传、拥塞算法、路径 MTU 探测或流量分类结论。外层已启用的 QUIC 包信封仍独立作用于每个分片；分片不改变 LC-1 认证和加密边界。

完整协议条款、计量口径和限制见 [TRANSPORTS.md](TRANSPORTS.md#实验性原生-quic-数据报分片v2300)、[PROTOCOL.md](PROTOCOL.md#71-原生-quic-数据报的应用层分片v2300实验性) 与 [LC_VNEXT.md](LC_VNEXT.md)。

## 面板与实现位置

管理面板在 QUIC 原生数据报选项下增加数值输入 `原生数据报分片线上限（字节）`。未启用原生数据报时禁用并清为零；启用后零表示关闭，否则只接受 `128..1200`。保存通过既有的整对象运输配置 API，回读、重载、切换其他传输模式及双语提示一同覆盖，避免旧表单整对象保存时静默清掉新字段。

- [quic_datagram_fragment.go](../internal/lc/quic_datagram_fragment.go)：常量、拆分、逐会话重组及资格/长度/寿命/容量边界。
- [quic_datagram.go](../internal/lc/quic_datagram.go)、[session.go](../internal/lc/session.go)、[client.go](../internal/lc/client.go)、[server.go](../internal/lc/server.go)：原生发送、超限丢弃、收到分片后的重组接线与新会话配置快照。
- [transport.go](../internal/lc/transport.go)：字段归一化与约束；[TransportPanel.tsx](../webui/src/TransportPanel.tsx)、[types.ts](../webui/src/types.ts)、[i18n.ts](../webui/src/i18n.ts)、[styles.css](../webui/src/styles.css)：表单、校验、双语和样式。
- [quic_datagram_fragment_test.go](../internal/lc/quic_datagram_fragment_test.go)、[transport_integration_test.go](../internal/lc/transport_integration_test.go)、[panel.spec.js](../e2e/tests/panel.spec.js)：配置拒绝矩阵、独立拆分与乱序重组、重复/过期/容量/畸形输入边界、真实 QUIC 回环经 512 字节分片承载约 6 KiB UDP 业务报文，以及真实 Chromium 的禁用、范围提示、保存和重载。

## 自动化验证与正式发布

本机只做 `gofmt`、`git diff --check` 与源码审阅，不以本机替代真实 Go、TypeScript 或浏览器构建。最终实现提交 `51f5912269f465a71a76f002039310656f5adb8b`（`51f5912`）先以普通 `main` 推送通过候选检查，再为同一提交创建 annotated tag `v2.30.0`（标签对象 `15d5d91a0f29ec7dbf0fe5d9c90a10346516ed5a`）。开发中首笔普通提交 `816e77c` 的远端编译检查发现 `session.go` 使用 `time.Now` 但缺 `time` 导入；补一行导入后的 `51f5912` 才作为最终候选。`816e77c` 未打标签，也不作为候选成功证据。

[Release v2.30.0](https://github.com/LegspCpd/lc/releases/tag/v2.30.0) 于 `2026-12-30T15:45:14Z` 发布，非草稿、非预发布。以下全部为 GitHub Actions API 的实际结果：

| 流水线 | 实际结果 |
| --- | --- |
| [候选 main Test 52782467970](https://github.com/LegspCpd/lc/actions/runs/52782467970) | 成功，3/3，`15:38:38Z` 更新；Dashboard 类型检查/Vite、Linux amd64 Vet/单测/回环集成、竞态/格式/脚本语法/基准全部通过。 |
| [候选 main Build 52782472714](https://github.com/LegspCpd/lc/actions/runs/52782472714) | 成功，18/18，`15:38:05Z` 更新；Dashboard 加 17 个 Linux/Android Go 目标。 |
| [候选非标签 Acceptance 52782679394](https://github.com/LegspCpd/lc/actions/runs/52782679394) | 成功；暂存核对 `15:38:14Z–15:39:24Z`、默认真实 Chromium `15:39:26Z–15:40:48Z`、rootless 真实 Chromium `15:39:26Z–15:41:13Z`。发布和公开下载三项按非标签预期跳过。 |
| [正式 tag Test 52782978712](https://github.com/LegspCpd/lc/actions/runs/52782978712) | 成功，3/3，`15:41:48Z` 更新。 |
| [正式 tag Build 52782977389](https://github.com/LegspCpd/lc/actions/runs/52782977389) | 成功，18/18，`15:41:27Z` 更新。 |
| [正式 Acceptance and Release 52783277221](https://github.com/LegspCpd/lc/actions/runs/52783277221) | 首次尝试即成功，6/6，`15:45:43Z` 更新；真实浏览器两档安装、正式发布和公开下载冒烟见下。 |

18 个构建目标是 Dashboard，加 Linux `386`、`amd64`、`arm`、`arm64`、`loong64`、`mips`、`mipsle`、`mips64`、`mips64le`、`ppc64`、`ppc64le`、`riscv64`、`s390x` 与 Android `386`、`amd64`、`arm`、`arm64`。这是跨目标编译成功的证据，不等于每种 CPU 或移动设备都做过真机运行。

正式验收全部作业均成功，没有重试或环境性跳过：

| 正式运行作业 | 实际完成区间（UTC）与结果 |
| --- | --- |
| Verify tests and stage artifacts | `15:41:36Z–15:42:31Z`，成功。 |
| Default install + real Chromium acceptance | `15:42:33Z–15:44:14Z`，成功。 |
| Rootless user install + real Chromium acceptance | `15:42:33Z–15:44:28Z`，成功。 |
| Publish tagged release assets | `15:44:36Z–15:45:16Z`，成功。 |
| Download published Linux release and smoke-test rootless install | `15:45:19Z–15:45:26Z`，成功。 |
| Download published Linux release and smoke-test install | `15:45:19Z–15:45:42Z`，成功。 |

因此默认安装和 rootless 用户安装均通过真实 Chromium 面板操作，其中包括新运输字段的禁用、非法输入提示、保存、重载回显及后续安装客户端回显；正式发布后的两种 Linux 安装路径也分别从公开 Release 下载该标签的精确产物并冒烟通过。

### 公开资产与独立核验

[Release API](https://api.github.com/repos/LegspCpd/lc/releases/tags/v2.30.0)（release id `504148778`）列出 **36 个公开资产**，全部状态 `uploaded`，合计 `265,881,072` 字节：

- 17 个平台 `.tar.gz` 与对应的 17 个独立 `.sha256` 文件；平台集合与上列 17 个 Go 目标相同。归档最小 `14,746,673` 字节（`lc-linux-mips64le.tar.gz`），最大 `16,594,487` 字节（`lc-android-386.tar.gz`）。
- `install.sh` `7,862` 字节，合并清单 `SHA256SUMS` `1,506` 字节。

发布后从公开下载地址获取全部 36 个文件到仓库外临时目录，独立计算每个文件的 SHA-256 与 API 的 `digest` 对照。第一次传输中 `lc-android-arm64.tar.gz` 的下载流提前结束，只收到 `14,238,784/15,600,143` 字节，摘要不符；未修改或重新发布资产，对这份临时下载断点续传补齐后大小正确，SHA-256 `7a158e898b34c5e6acadff1e41535a31eda97f5b69e34770196cfd81ec05762e` 与 API 一致。对完整下载集合重新逐文件核对的结果是：**API 摘要 36/36 一致、0 不匹配；`SHA256SUMS` 列的 17 个归档 17/17 一致、0 不匹配；下载总字节 `265,881,072` 与 API 合计相同**。临时下载随后清理。

其中 `SHA256SUMS = 14f563597f6e691fd7e428dbb30a60411c2d6b9d1d65f1be124d99d2927cc2a8`，`install.sh = 55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`，`lc-linux-amd64.tar.gz = a1ee5ef1eb121eae14d957676ac13b9b96ca1b4a17b9db4141553ff057c6af95`。这些摘要只证明下载内容与 GitHub 所列资产及合并清单相符，不是代码签名、独立安全审计或防篡改存储证明，也不扩大上面的协议边界。正式标签及其资产保持不动；后续收尾文档只增加核验记录，不改实现、不重建产物。

### 收尾文档 HEAD 回归

新增本发布说明的首笔文档提交 `d22b411aeac70b5d095f50571992f11abd73e0a7`（`d22b411`，只新增本文件）也经过托管流水线复核：

- [文档 HEAD Test 52786050370](https://github.com/LegspCpd/lc/actions/runs/52786050370)：成功，3/3，`2026-12-30T15:58:40Z` 更新。
- [文档 HEAD Build 52786050166](https://github.com/LegspCpd/lc/actions/runs/52786050166)：成功，18/18，`2026-12-30T15:58:10Z` 更新。
- [文档 HEAD 非标签 Acceptance 52786256591](https://github.com/LegspCpd/lc/actions/runs/52786256591)：首次尝试成功，`2026-12-30T16:01:15Z` 更新。暂存核对 `15:58:26Z–15:59:19Z`、根用户默认安装真实 Chromium `15:59:22Z–16:01:14Z`、rootless 用户安装真实 Chromium `15:59:21Z–16:00:46Z` 均成功；三个发布/公开下载作业按非标签预期跳过。这次运行只补充文档回归证据，不重新发布、不替换标签或公开资产。
