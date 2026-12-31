# lc v2.47.0 — 离线流量诊断只读支持 pcapng 输入

发布日期：2026-12-31。

本版为实验性离线诊断命令 `lc traffic-report` 与 `lc traffic-compare` 增加
pcapng 只读输入支持，同时保留原有 classic pcap 路径、命令参数、两个稳定
JSON schema（`lc-traffic-report/v1`、`lc-traffic-compare/v1`）与全部统计
口径。解析器按捕获起始 magic 识别格式，不依赖文件扩展名；两种格式都由
内置解析器在本机读取，不调用 libpcap、不抓包、不解密、不执行捕获内容、
不建立网络连接、不改写输入文件。本版没有修改 LC-1 握手、记录层、外层
载体、QUIC 数据报、配置字段、默认值、Web 控制台或客户端 bundle。

## 输入识别与 pcapng 能力

- `AnalyzePCAP` / `AnalyzePCAPFile`、`lc traffic-report -pcap FILE` 与
  `lc traffic-compare -baseline FILE -candidate FILE` 现在都接受 classic
  pcap（微秒/纳秒、大端/小端）或 pcapng。前四字节为 `0a0d0d0a` 时进入
  pcapng 读取器，否则继续走原 classic pcap 路径；classic 的全局头与记录
  校验、统计排序规则和错误语义保持不变。
- pcapng 读取器支持 Section Header Block（`0x0A0D0D0A`）、Interface
  Description Block（`0x00000001`）、Enhanced Packet Block
  （`0x00000006`）以及已废弃的 Packet Block（`0x00000002`，16 位接口号）。
  每个 section 按自己的 byte-order magic 选择大端或小端，新 section 重置
  接口表并可使用另一种字节序。每个 section 最多 4096 个接口；同一
  section 或不同 section 的接口可以声明不同的受支持链路类型，每个包按
  所属接口的 link type 解析。
- 报告的顶层 `capture.link_type` 只回显全文件第一个 Interface Description
  Block 的链路类型；流与计数不按接口或 section 拆分，不同接口的时间戳
  各自换算后直接比较，不校准时钟域差异，也不代表同一真实时刻。
- Interface Description Block 的选项只解释 `if_tsresol`（code 9，恰好
  1 字节）与 `if_tsoffset`（code 14，恰好 8 字节有符号整数秒）；其余已知
  或未知选项按长度跳过，遇到 `opt_endofopt` 后忽略同块剩余字节。缺省
  `if_tsresol` 为 `10^-6` 秒（微秒）。支持十进制 `10^-n`（`n` 为
  `0..19`）与二进制 `2^-n`（`n` 为 `0..63`）分辨率；时间戳
  `high<<32 | low` 先换算为 Unix 纳秒，细于 1 纳秒的结果向零截断。
  `if_tsoffset` 在换算后按秒偏移加减，正偏移溢出或负偏移使结果早于 Unix
  epoch 时报错。`if_tzone` 等其它元数据不参与计算。
- 未知块类型（例如名称解析块 NRB、接口统计块 ISB 和自定义块）按声明的
  总长度整体跳过，不解释其内部结构。Simple Packet Block（type 3）不带
  时间戳，本版明确拒绝并提示不受支持，不为其伪造时间零值；可先在隔离的
  分析环境中用抓包工具重新导出为 Enhanced Packet Block 或 classic pcap
  （例如 `editcap -F pcapng input.pcap`、`editcap -F pcap input.pcapng
  output.pcap`，`lc` 自身不调用这些命令）。
- pcapng 记录 `original > captured` 时的截断口径与 classic 相同：该记录
  计入 `truncated_packets` 和全局 `wire_bytes`，跳过链路/IP/传输层解析与
  流统计；全局时间戳仍包含它。有效载荷长度、包长分布、单向流键、非负
  到达间隔、乱序计数、最近秩百分位与描述性边界均未改变。

## 边界、拒绝与兼容

- 每个 pcapng 块的总长度字段必须为 4 的倍数、至少 12 字节且不超过
  16 MiB，块头与块尾长度必须一致。Single packet 的 captured length 不得
  大于 original length 或 1 MiB；`original` 本身不设 1 MiB 上限。包数据按
  4 字节对齐并须完整存在于块内，否则报错。
- 无效 byte-order magic、不支持的 pcapng 主版本（只接受 1）、段头过短
  或截断、块头部分缺失、块体/块尾截断、块尾长度不一致、不支持的链路类型
  （classic pcap 与 pcapng 均沿用原白名单）、过短的 IDB 或包块、
  `if_tsresol` / `if_tsoffset` 选项长度错误、`opt_endofopt` 长度非零、
  选项值或对齐填充越过 IDB、未知接口号、captured 超界、Simple Packet
  Block、时间戳换算溢出或负时间戳均返回非零错误，不输出部分报告，不静默
  修补、不截断后继续。
- 包数与流数的默认值和硬上限沿用 `TrafficReportOptions` 与
  `-max-packets` / `-max-flows`：默认 1,000,000 条记录、65,536 条单向流，
  硬上限 10,000,000 与 262,144；超限立即报错。每个 section 的接口数上限
  为 4096。所有读取都来自不可信离线输入，不跟随捕获中的路径或指针。
- `traffic-compare` 的 baseline 与 candidate 各自可为 classic pcap 或
  pcapng，也可混用；两侧分别回显自己的捕获统计，不要求链路类型相同。
  分桶（低于 2048 精确，其余按二次幂）、2101 个桶、总体变差距离公式、
  任一侧无样本时省略 `total_variation`、无通过阈值与无显著性声明均沿用
  `v2.28.0`。本版不改变 JSON 字段或文本中的指标含义。
- 这是对常见 pcapng 捕获子集的实验性只读支持，不是完整的 pcapng 生态
  兼容声明：不提供抓包、解密、名称解析、接口统计块解读、按接口报告、
  Simple Packet Block 或任意第三方扩展块语义。它只减少输出字段，不匿名化
  上游捕获，也不构成抗探测、分类不可区分或真实浏览器抓包拟合证据。

## 代码范围与回归验证

- `internal/lc/pcap.go` 抽出 classic pcap 与 pcapng 共用的 `pcapAnalyzer`
  计数/流/时间戳累积逻辑；`AnalyzePCAP` 先读取四字节 magic 分流，
  classic 读取器保留原校验。新增 pcapng 常量、`pcapngInterface` /
  `pcapngPacket`、`analyzePCAPNG`、`readPCAPNGSectionHeader`、
  `validatePCAPNGBlockLength`、`parsePCAPNGInterface`、
  `parsePCAPNGPacketBlock`、`pcapngTimestamp` 与 `mulUint64`（仅用标准库
  `math/bits`，无新依赖）。`decodePCAPMagic` 移除 pcapng 拒绝分支，未知
  magic 文案改为 `not a classic pcap or pcapng capture`。
- 新增 `internal/lc/pcapng_test.go`，含合成 pcapng 块/段/IDB/EPB/旧
  Packet Block/SPB 编码辅助与四个顶层测试：
  `TestAnalyzePCAPNGMatchesClassicMixedFlows` 验证同一组混合记录经 pcapng
  与 classic 解析得到深度相等报告（含截断、分片、VLAN、IPv6 扩展头与乱序
  流），临时 `.pcapng` 文件同样相等，并验证 classic 与 pcapng 比较的三个
  指标样本数一致且 TV 为零；`TestAnalyzePCAPNGTimestampResolutionsAndOffsets`
  覆盖大端、纳秒 `if_tsresol`、正 `if_tsoffset`、二进制亚纳秒向零截断与
  旧 Packet Block；`TestAnalyzePCAPNGSectionsInterfacesAndUnknownBlocks`
  覆盖大小端 section 切换、Ethernet 与 raw-IP 接口同流合并、未知 IDB
  选项及未知/自定义块跳过；`TestAnalyzePCAPNGRejectsMalformedInput` 以
  三十余个表驱动用例核对上述拒绝文案、限额与无部分报告。
- `internal/lc/pcap_test.go` 仅把混合记录构造提取为 `testMixedRecords`
  供两种格式复用，并把原“pcapng 不支持”与未知 magic 两个断言更新为新
  错误语义；其余既有单测未放宽。`internal/lc/pcap_format.go` 文本标题与
  空流提示改为中性的 classic pcap 或 pcapng / capture records 措辞；
  `internal/lc/traffic_compare.go` 仅更新注释；`cmd/lc/main.go` 仅更新
  `traffic-report` / `traffic-compare` 的帮助文本与 `-pcap` /
  `-baseline` / `-candidate` 参数说明。
- 文档同步：`README.md`、`docs/TRAFFIC_REPORT.md`、`docs/LC_VNEXT.md` 与
  本发布说明。Go 线协议、面板 API、Web 前端、bundle、配置兼容性、旧
  classic pcap 的报告/比较行为与默认值不受影响；本版只扩展离线输入格式。

## 候选与正式证据

待 GitHub Actions 托管运行结果回填。

### 正式标签与公开产物

正式标签与公开资产证据待发布后回填。
