# lc v2.28.0 — 离线抓包分布比较诊断

发布日期：2026-12-30。

这是一个只增加离线诊断工具的增量：`lc traffic-report` 在 `v2.16.0` 提供单份
classic pcap 的逐流描述统计；`v2.28.0` 增加 `lc traffic-compare`，用同一
解析口径比较两份捕获的包长与到达间隔量化分布。它不修改 LC-1、SOCKS5、
中继、QUIC/包信封、fleet、订阅、面板、认证、配置或默认行为，也没有改变
`traffic-report` 的 JSON schema。旧客户端、旧配置和默认路径保持。

## 新增能力

```sh
lc traffic-compare -baseline baseline.pcap -candidate candidate.pcap
lc traffic-compare -baseline baseline.pcap -candidate candidate.pcap -json
lc traffic-compare -baseline baseline.pcap -candidate candidate.pcap -max-packets 100000 -max-flows 4096
```

两份抓包都是只读本地输入，工具不抓包、不联网、不发送或执行捕获内容、不解密、
不自动改变发送参数。`-json` 写出 `lc-traffic-compare/v1`，默认写出文本；
`-max-packets` / `-max-flows` 对两份输入分别生效，错误不产生部分比较。两个
文件依次读取，没有并发发送或逐包配对。完整用法、示例与限制见
[TRAFFIC_REPORT.md](TRAFFIC_REPORT.md#离线比较lc-traffic-comparev2280实验性)。

输出保留两份捕获原有的聚合计数（含时间戳、线上字节等元数据），不输出逐流
地址/端口、载荷、包级时间戳或原始样本。三个新增指标为：

- `wire_length`：每个已分析包一次，单位字节，取 pcap 声明的原始线上长度。
- `payload_length`：每个已分析包一次，单位字节，去掉链路/IP/TCP/UDP 头后的
  有效载荷长度；是加密前后与计费均不同的线观测口径。
- `inter_packet_gaps_ns`：每个单向 TCP/UDP 流内相邻且不倒退的记录一次，
  单位纳秒；不跨方向或跨流，不制造负间隔，首包不贡献。

### 固定量化、精确算术且无阈值

长度与间隙都进入固定的 2101 桶直方图：`v < 2048` 单独成桶，`v >= 2048`
按二次幂区间合并。`2048..4095`、`4096..8191` 等各共享一桶，`uint64`
最大值也有明确桶。阈值以下保留逐单位差异，以上会丢失同桶幅值差异，TV 不随
未量化距离线性变化。

对每个指标，设两侧总样本数为 `A`、`B`，两侧各桶计数为 `a_i`、`b_i`，则：

```text
TV = sum_i |a_i * B - b_i * A| / (2 * A * B)
```

分子用整数交叉乘积求差并累加，再以浮点除得结果。TV 在 `[0,1]` 内，只描述
归一化比例：`0` 为同一组非空桶上的比例一致，`1` 为非空桶完全不相交；
样本量成比例变化不变。任一侧没有该指标的样本时，JSON 省略
`total_variation`，保留两侧样本数，文本显示 `unavailable`。捕获的聚合统计、
桶化结果和 TV 不回灌到任何配置或运行中的传输。

这不是统计假设检验、分类器、通过阈值、自动调参或对真实观察者的检测率估计。
它不做逐包配对、置信区间、标注数据拟合或真实浏览器/受限网络实验；相同
边缘分布也不表示时序或同一应用。无样本、样本稀疏、单包、不同捕获点偏差、
包数差异与量化损失都可能使读数不宜过度解释。它不能作为“强随机”、抗分类、
抗封锁或“看起来像某应用”的证明。

## 实现位置

- [traffic_compare.go](../internal/lc/traffic_compare.go)：独立比较 schema、
  定长直方图与分桶、整数分子 TV、公开的 `CompareTrafficFiles` /
  `CompareTrafficCaptures`、`WriteTrafficComparison`。
- [pcap.go](../internal/lc/pcap.go)：只给内部比较路径附加可选的三个采样
  直方图；普通 `traffic-report` 不分配这些直方图，既有字段/行为不变。
- [main.go](../cmd/lc/main.go)：`traffic-compare` 子命令、参数校验和 JSON/
  文本输出入口。
- [traffic_compare_test.go](../internal/lc/traffic_compare_test.go)：分桶、
  距离算术、相同/部分重叠/单包合成夹具、JSON/文本、失败写出与拒绝输入。

## 自动化验证

本机仍只做静态检查（`gofmt`、`git diff --check`）；真实编译、单元、竞态、
集成、跨平台构建和浏览器回归由 GitHub Actions 执行。

实现提交 `14495cd` 的首次 Test 因新增测试中两组期望值写错而失败，编译、
Vet 与 Build 均通过；随后仅两次修改测试夹具/期望：

- `74ee850` 把“不相交”夹具从与 baseline 共享的 4096 桶改为独立桶；
- `caf259c` 修正混合分布的手算期望为正确的 `0.5`。

功能代码自 `14495cd` 起未因这些测试失败改变。修正候选
`caf259c571128fda8e7039c7180a8d47ef74f973` 的托管流水线：

| `main` 流水线 | 实际结果 |
| --- | --- |
| [Test 52755448981](https://github.com/LegspCpd/lc/actions/runs/52755448981) | 成功，3/3。Dashboard 类型检查/Vite、Linux amd64 Vet/单元与回环集成、Race/格式/脚本语法/记录层基准均通过。 |
| [Build 52755448999](https://github.com/LegspCpd/lc/actions/runs/52755448999) | 成功，18/18：Dashboard 与 Linux 386/amd64/arm/arm64/mips/mipsle/mips64/mips64le/ppc64/ppc64le/s390x/riscv64/loong64、Android 386/amd64/arm/arm64。 |

新增比较器测试实际覆盖：2047/2048/4095/4096/`1<<63`/最大值分桶边界；计数
成倍但比例相同的 TV 0；不相交支持 TV 1；`{100×3,200}` 对 `{100,300}` 的
TV 0.5；空侧不可用；同份混合抓包的三个 TV 均 0 且间隙样本数与既有报告
一致；只改第二个包长度的捕获得到包长 TV 0.5、相同间隙 TV 0；单包两侧间隙
不可用且包长 TV 1；JSON schema/字段/数值与无逐流地址；文本与写失败；文件
输入、缺失文件、空/错误候选、包数上限和错误标签。测试不调用真实网络或
真实抓包器，不验证真实浏览器拟合、检测规避或第三方协议。

## 标签前浏览器验收

非标签 [Acceptance and Release 52755708276](https://github.com/LegspCpd/lc/actions/runs/52755708276)
验证了实际安装包的两条浏览器路径。首轮唯一失败是托管运行器的既有环境冲突：
默认安装的 root 服务起监听 `:443` 时，该虚拟机上的 `outbound-proxy` 正占用
`127.0.0.2:443`，日志为 `listen tcp :443: bind: address already in use`；
rootless 用户安装及其 Chromium 验收已同时通过。未改动产品代码或工作流，
对同一提交执行托管 `--failed` 重跑（attempt 2）后：

- `Verify tests and stage artifacts`：成功；
- `Default install + real Chromium acceptance`：成功；
- `Rootless user install + real Chromium acceptance`：成功。

非标签运行按设计跳过发布和公开资产下载测试。因此这次浏览器证据针对
`caf259c` 对应代码；正式版本的发布与下载证据见下一节。

## 正式标签与公开产物

2026-12-30 正式推送 annotated tag `v2.28.0`（标签对象
`77ed3c0d4458ad1b442783af88cd54d751d6399a`，指向提交
`cfbdb1dcbca9f2d674c4a56c092f6240cf7483e7`；包含功能 `14495cd`、两次
测试修正 `74ee850`/`caf259c`、文档 `cfbdb1d`）。正式
[Release v2.28.0](https://github.com/LegspCpd/lc/releases/tag/v2.28.0)
于 `2026-12-30T13:17:58Z` 发布，非草稿、非预发布。

该提交的 `main` 与标签构建均由托管流水线实际验证：

| 正式流水线 | 实际结果 |
| --- | --- |
| [main Test 52757090086](https://github.com/LegspCpd/lc/actions/runs/52757090086) | 成功，3/3，`2026-12-30T13:13:39Z` 更新。 |
| [main Build 52757090106](https://github.com/LegspCpd/lc/actions/runs/52757090106) | 成功，18/18，包含 Dashboard 及上表全部 Linux/Android 目标。 |
| [tag Test 52757098135](https://github.com/LegspCpd/lc/actions/runs/52757098135) | 成功，3/3，`2026-12-30T13:14:20Z` 更新。 |
| [tag Build 52757098406](https://github.com/LegspCpd/lc/actions/runs/52757098406) | 成功，18/18，`2026-12-30T13:14:23Z` 更新。 |
| [正式 Acceptance and Release 52757516940](https://github.com/LegspCpd/lc/actions/runs/52757516940) | 成功，6/6；暂存核对、默认与实际 Chromium、rootless 与实际 Chromium、标签资产发布、默认公开下载安装冒烟、rootless 公开下载安装冒烟全部通过，`2026-12-30T13:18:22Z` 更新。 |

同一提交先由 main 推送运行的
[Acceptance 52757294923](https://github.com/LegspCpd/lc/actions/runs/52757294923)
也成功完成暂存核对与两档实际浏览器验收（3 项成功），按非标签预期跳过
3 个发布/下载作业；它不是正式发布证据，以上 `52757516940` 的六项才是。
正式运行中默认浏览器作业的实际墙钟区间为 `13:15:23Z–13:17:17Z`，
rootless 为 `13:15:23Z–13:16:52Z`；两个公开下载冒烟分别于 `13:18:09Z`
和 `13:18:22Z` 成功结束。

Release API 列出 **36 个公开资产**，全部状态为 `uploaded`：

- 17 个 `.tar.gz` 平台归档与对应的 17 个 `.sha256` 文件：Android
  `386`、`amd64`、`arm`、`arm64`；Linux `386`、`amd64`、`arm`、`arm64`、
  `loong64`、`mips`、`mipsle`、`mips64`、`mips64le`、`ppc64`、`ppc64le`、
  `riscv64`、`s390x`。归档大小从 `15,333,621` 字节（Linux arm）到
  `16,565,701` 字节（Android 386）。
- `install.sh`（7,862 字节）与合并清单 `SHA256SUMS`（1,506 字节）。

发布后的只读核验从公开 Release 下载了全部 36 个文件（临时目录核验后清理）：
17 个归档通过 `sha256sum -c SHA256SUMS`；随后在下载目录逐个计算全部 36 个
文件的 SHA-256，与 GitHub Release API 提供的 `digest` 比较为
**36/36 一致、0 不匹配**。其中
`SHA256SUMS = 8a261dca67074a49f862f4bc5e7cf3a46fec7174e1b27ba19a043b9d6fffbfca`，
`install.sh = 55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`。
公开归档未声称经过代码签名或独立审计；哈希一致只表示下载内容和发布清单
相符，不代替独立安全评审或真实网络拟合实验。

正式标签与已发布资产保持不动；此后仅本验证记录和文档同步进入 `main`，
不修改实现、不复用第一次 `main` 运行的结果替代正式标签运行，也不重建
本次产物。记录本节时的文档提交 `0c0399a` 已由托管流水线实际复核：

- [Test 52758765366](https://github.com/LegspCpd/lc/actions/runs/52758765366)：
  成功，3/3，`2026-12-30T13:23:38Z` 更新；
- [Build 52758765259](https://github.com/LegspCpd/lc/actions/runs/52758765259)：
  成功，18/18，`2026-12-30T13:23:07Z` 更新；
- [Acceptance 52758990987](https://github.com/LegspCpd/lc/actions/runs/52758990987)：
  暂存核对、默认实际 Chromium 与 rootless 实际 Chromium 三项成功，按非标签
  预期跳过发布及两个公开下载作业，`2026-12-30T13:25:44Z` 更新。

这些结果只陈述实际核验过的测试、浏览器安装、公开摘要和权限/失败边界，
不扩大为第三方安全审计、防篡改存储证明、所有目标架构真机测试、真实网络
拟合或生产适用性认证。
