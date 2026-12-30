# lc v2.29.0 — 实验性原生 Salamander 同格式 QUIC 包层

发布日期：2026-12-30。

这是一个默认关闭的可选包层增量，不新增传输、端口、ALPN、认证方式、依赖或
配置格式。`v2.13.0` 留下的 `salamander` 选项仍然可用，继续表示 lc 自有的
ChaCha20-Poly1305 包信封；新选项 `salamander-native` 在同一个外层位置采用
上游 Salamander 的盐值 XOR 数据报构造。默认 `none`、旧配置、LC-1 会话记录、
SOCKS5、fleet、订阅、访问控制和其它面板功能保持。这里只声明**数据报构造
同格式**，不是完整 Hysteria2 客户端/服务端互操作，也不是新的安全边界。

## 配置和线上格式

两端在 `transport` 中使用相同的档与 PSK；示例仅说明字段，不是生产密钥：

```json
"transport": {
  "mode": "quic",
  "path": "/lc/v1/quic",
  "fingerprint": "golang",
  "lc_quic_packet_obfuscation": "salamander-native",
  "lc_quic_packet_password": "replace-with-a-shared-secret"
}
```

PSK 去除首尾空白后须为 4–1024 个 UTF-8 字节；4 字节下限与上游一致，1024
字节上限是 lc 的本地配置限制，不是上游包格式的限制。另一个选项仍要求
16–128 字节，两个范围不混用。使用新档时，两端都须升级；旧二进制不认识
`salamander-native` 并会拒绝该配置，不承诺自动降级。

对每个交给 UDP 套接字的非空 QUIC 报文明文 `P`，lc 用 `crypto/rand` 取新的
8 字节盐 `S`，计算 `K = BLAKE2b-256(PSK || S)`，发出
`S || (P XOR K 循环重复)`。固定只增加 8 字节，无认证标签或随机填充；最大
明文报文为 `65507 - 8 = 65499` 字节，空报文、超限报文或系统随机源失败不发送。
接收时长度不超过 8 字节的外层数据报在包层丢弃，其余总是解掩码交给 QUIC。
错误 PSK、损坏报文和旧密钥不会被该层认证，须由 QUIC 自身的认证保护拒绝。

包层构造核对自 [apernet/hysteria 的 `extras/obfs/salamander.go`](https://github.com/apernet/hysteria/blob/8dcf134363dfbb333ad7c312a745d463aa8f5218/extras/obfs/salamander.go)
（master 提交 `8dcf134363dfbb333ad7c312a745d463aa8f5218`）。
上游该提交用 `math/rand` 生成盐；lc 用系统 CSPRNG，不改变线上构造。两者
都不提供该层的认证、独立防重放或抗主动流量分析保证。知道 PSK 的人可以
生成或解开外层；隐私和身份仍依赖原有的 TLS 1.3 证书校验与 LC-1 认证。

## 操作、兼容与边界

- 面板传输卡第三项是 `Salamander native (salt XOR)` / `Salamander 原生（盐值 XOR）`；
  它校验自己的 PSK 范围、清除 `none` 时的密钥，并使用已认证的运输配置 API。
  PSK 仍随受保护的 `panel.json`、概览 API、`server.json` 与客户端 bundle，
  不是浏览器本地秘密。原生档文案明确说明没有认证标签或填充，不沿用旧 AEAD
  的口径。
- 包层档或 PSK 改变时，中继关闭已登记的旧 QUIC 会话，重新下载 bundle 并重连。
  legacy 的错误密文在包层丢弃；native 的错误字节交给 QUIC 认证拒绝。两者
  都不发明新的防重放窗口。legacy 的 AEAD、MTU/开销与非法密文行为保持不变。
- 本版没有实现 Hysteria2 的协议/认证/ALPN/拥塞控制，没有 Brutal、Gecko 或
  抗分类实证，也没有运行上游二进制或独立原生对端的端到端互通实验。测试中的
  native 两端都是 lc 的同一新实现，不应当作第三方互操作证书。

完整参数、上游对照和适用范围见 [TRANSPORTS.md](TRANSPORTS.md#实验性可选的-quic-包信封v2130)
与 [PROTOCOL.md](PROTOCOL.md#6-实验性扩展)。下一阶段总表见 [LC_VNEXT.md](LC_VNEXT.md)。

## 实现位置

- [quic_packet.go](../internal/lc/quic_packet.go)：保留 legacy AEAD，增加 native
  盐值生成、掩码、长度边界与档位比较；仅在启用外部包层时使用。
- [transport.go](../internal/lc/transport.go)：配置名称、PSK 上下限、QUIC 模式
  约束与热替换身份；`none`/legacy 保持原值。
- [TransportPanel.tsx](../webui/src/TransportPanel.tsx)、[types.ts](../webui/src/types.ts)、
  [i18n.ts](../webui/src/i18n.ts)：第三档选择、范围校验、双语提示和持久化回显。
- [quic_packet_test.go](../internal/lc/quic_packet_test.go)、[transport_api_test.go](../internal/panel/transport_api_test.go)、
  [panel.spec.js](../e2e/tests/panel.spec.js)：原生构造与边界、配置/凭据/bundle
  持久化、真实浏览器操作及其对后续安装客户端验收的兼容。

## 自动化验证

本机只做静态检查（`gofmt`、`git diff --check`、E2E JavaScript 语法检查），
不以本机替代真实 Go/TypeScript 构建或浏览器。固定金标准向量另用 Python
`hashlib.blake2b(digest_size=32)` 独立计算后写入测试。真实编译、单元、竞态、
回环集成、Dashboard 类型检查、跨平台构建和浏览器验收由 GitHub Actions 执行。

### 候选与正式标签

实现提交 `c75972adc65abe9ee7a1074a3164b61a1835feea`（短 `c75972a`）先以
普通 `main` 推送验证，随后为同一提交创建 annotated tag `v2.29.0`（标签对象
`f61da8b6a37ef993722dcbe53c180e7b4cd503c9`）。[Release v2.29.0](https://github.com/LegspCpd/lc/releases/tag/v2.29.0)
于 `2026-12-30T14:45:09Z` 正式发布，非草稿、非预发布。

| 流水线 | 实际结果 |
| --- | --- |
| [候选 main Test 52768025133](https://github.com/LegspCpd/lc/actions/runs/52768025133) | 成功，3/3；Dashboard 类型检查与 Vite、Linux amd64 Vet/单测/回环集成、竞态/格式/脚本与浏览器测试语法/基准全部通过。 |
| [候选 main Build 52768024971](https://github.com/LegspCpd/lc/actions/runs/52768024971) | 成功，18/18；Dashboard 与 Linux/Android 目标产物全部构建成功。 |
| [候选非标签 Acceptance 52768271397](https://github.com/LegspCpd/lc/actions/runs/52768271397) | 成功；暂存产物核对、默认安装真实 Chromium、rootless 用户安装真实 Chromium 三项通过，按非标签预期跳过三个发布/公开下载作业。 |
| [tag Test 52768925148](https://github.com/LegspCpd/lc/actions/runs/52768925148) | 成功，3/3，`2026-12-30T14:23:29Z` 更新。运行 `Test` 的实际结论由 Actions API 核验；本地 `gh run watch` 包装命令遇到一次 TLS 握手超时，不代表工作流失败。 |
| [tag Build 52768925025](https://github.com/LegspCpd/lc/actions/runs/52768925025) | 成功，18/18，`2026-12-30T14:23:21Z` 更新。 |
| [正式 Acceptance and Release 52769230314](https://github.com/LegspCpd/lc/actions/runs/52769230314) | 第 2 次运行成功，6/6，`2026-12-30T14:45:37Z` 更新；正式标签发布、公开下载和两档安装验收见下。 |

18 个构建目标为 Dashboard，加上 Linux `386`、`amd64`、`arm`、`arm64`、
`loong64`、`mips`、`mipsle`、`mips64`、`mips64le`、`ppc64`、`ppc64le`、
`riscv64`、`s390x` 与 Android `386`、`amd64`、`arm`、`arm64`。构建成功
表示对应 Go 目标的产物生成成功，不等于每种 CPU/移动设备都做了真机运行。

### 正式安装验收及环境性重试

正式运行第一次尝试（run attempt 1）的
`Verify tests and stage artifacts`（`14:23:28Z–14:24:01Z`）成功；
`Rootless user install + real Chromium acceptance`
（`14:24:04Z–14:41:01Z`）成功。默认 root 安装的浏览器作业在
`14:25:16Z` 失败：托管运行器上的既有 `outbound-proxy` 进程占用
`127.0.0.2:443`，`lcd` 启动默认 `:443` 时反复报
`listen tcp :443: bind: address already in use`。这是运行器端口冲突，
不是本轮 Salamander 包层、配置或浏览器断言失败。该次尝试因此跳过发布及
两个公开下载冒烟，不能算作最终成功证据。

未改产品代码、测试或工作流，对同一提交和同一标签运行执行
`gh run rerun --failed`（attempt 2，`14:42:51Z` 开始）后六项全部成功：

| 正式运行作业 | 实际完成区间（UTC）与结果 |
| --- | --- |
| Verify tests and stage artifacts | `14:23:28Z–14:24:01Z`，成功；保留自第一次尝试。 |
| Rootless user install + real Chromium acceptance | `14:24:04Z–14:41:01Z`，成功；保留自第一次尝试。 |
| Default install + real Chromium acceptance | `14:42:54Z–14:44:21Z`，重试后成功。 |
| Publish tagged release assets | `14:44:27Z–14:45:11Z`，成功。 |
| Download published Linux release and smoke-test rootless install | `14:45:14Z–14:45:22Z`，成功。 |
| Download published Linux release and smoke-test install | `14:45:14Z–14:45:36Z`，成功。 |

因此实际默认安装及 rootless 用户安装都走过真实 Chromium 面板验收；发布后
两种 Linux 安装路径也都从公开 Release 下载了该标签的精确版本并冒烟验证。
rootless 作业在此次运行器上耗时较长，只记录实际观测，不将它当作性能数据。

### 公开产物及独立下载核验

Release API（release id `504070242`）列出 **36 个公开资产**，全部状态为
`uploaded`，合计 `265,522,669` 字节：

- 17 个 `.tar.gz` 平台归档及对应的 17 个 `.sha256` 文件：Android
  `386`、`amd64`、`arm`、`arm64`；Linux `386`、`amd64`、`arm`、`arm64`、
  `loong64`、`mips`、`mipsle`、`mips64`、`mips64le`、`ppc64`、`ppc64le`、
  `riscv64`、`s390x`。归档大小为 `14,723,129` 字节
  （`lc-linux-mips64le.tar.gz`）至 `16,570,071` 字节
  （`lc-android-386.tar.gz`）。
- `install.sh`（7,862 字节）与合并清单 `SHA256SUMS`（1,506 字节）。

发布后，使用公开 `browser_download_url` 实际下载全部 36 个文件至临时目录，
独立计算每个文件的 SHA-256，与 Release API 每个资产的 `digest` 比较：
**36/36 一致、0 不匹配**。同一临时目录的 `sha256sum -c SHA256SUMS` 还逐一
核对了全部 17 个归档，**17/17 一致、0 不匹配**；核验后已清理临时下载。
其中下载文件的摘要为
`SHA256SUMS = 1ba7ad73864583b961e168beb7f2c41d2847bd4c55c4164af503442b1fc5c702`、
`install.sh = 55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`。
这些哈希只证明下载内容与 GitHub 列出的资产及合并清单相符，不是代码签名、
独立安全审计或防篡改存储证明，也不扩大上面的协议边界。

正式标签及其资产保持不动；以下收尾只增加验证记录，不修改实现、不重建产物，
也不以候选 `main` 或标签前浏览器运行替代正式标签验收。

记录上节的第一笔文档提交 `dbb6b10013246981932b1f6ac447c9fae8f9be5e`（短
`dbb6b10`）也由托管流水线实际复核，而非只依赖上面的标签结果：

- [文档 HEAD Test 52774964693](https://github.com/LegspCpd/lc/actions/runs/52774964693)：
  成功，3/3，`2026-12-30T14:57:47Z` 更新；Dashboard、Linux amd64 单测及
  竞态/格式/脚本/浏览器测试语法/基准全部通过。
- [文档 HEAD Build 52774964705](https://github.com/LegspCpd/lc/actions/runs/52774964705)：
  成功，18/18，`2026-12-30T14:57:01Z` 更新；仍然是同一组 18 个目标。
- [文档 HEAD 非标签 Acceptance 52775183863](https://github.com/LegspCpd/lc/actions/runs/52775183863)：
  第 2 次运行成功，`2026-12-30T15:02:13Z` 更新。`Verify tests and stage
  artifacts`（`14:57:15Z–14:58:16Z`）与 `Rootless user install + real
  Chromium acceptance`（`14:58:18Z–14:59:23Z`）第一次尝试即成功；默认安装
  再次遇到相同的运行器 `127.0.0.2:443` 占用与 `:443` 绑定失败。未改代码或
  工作流，`--failed` 重跑（attempt 2）时默认真实 Chromium 作业于
  `15:00:45Z–15:02:12Z` 成功。三个发布/公开下载作业按非标签预期跳过；本运行
  只补充文档与浏览器回归证据，不重新发布或替换上面已核验的正式产物。

这里只陈述实际核验过的测试、安装后真实浏览器操作、公开摘要和权限/失败边界，
不扩大为第三方安全审计、防篡改存储证明、所有目标架构真机测试、真实网络
流量拟合或生产适用性认证。后续仅记录本节的文档提交不改实现或标签资产。
