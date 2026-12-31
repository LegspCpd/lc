# 离线流量元数据报告与比较（v2.16.0 / v2.28.0 / v2.47.0 / v2.48.0，实验性诊断）

`lc traffic-report` 读取已经捕获的 **classic pcap 或 pcapng** 文件（`v2.48.0`
起文件也可为 gzip 压缩，见下文），输出
TCP/UDP 单向流的长度和到达间隔描述统计。它是整形实验的离线分析工具，不是
抓包器、流量生成器、浏览器仿真器或抗探测证明；不读取业务内容，不执行其中
数据，也不建立网络连接。没有真实浏览器捕获拟合或独立审计结论。

## 使用

```sh
lc traffic-report -pcap capture.pcapng
lc traffic-report -pcap capture.pcap
lc traffic-report -pcap capture.pcapng.gz
lc traffic-report -pcap capture.pcap.gz -json > report.json
lc traffic-report -pcap capture.pcap -json > report.json
lc traffic-report -pcap capture.pcap -max-packets 100000 -max-flows 4096
```

`-json` 输出 `lc-traffic-report/v1` schema；省略时输出便于终端查看的文本。
`-pcap` 必填，不接受额外位置参数。命令只读输入，不写抓包或报告文件，标准
输出由调用者自行重定向。工具不要求 root；在隔离实验环境中抓包后，可以把
文件交给 `lc`。Linux/Android 的 `lc` 二进制包含此离线命令，不依赖 libpcap。
两种捕获格式都由内置只读解析器处理，在需要时先完成有界 gzip 解压，再按解压
后的起始 magic 识别，不以扩展名判断。

## 输入与资源边界

- 输入可以是 classic pcap（微秒/纳秒、大端/小端），也可以是 `v2.47.0` 起的
  pcapng（见下文子节）；两者都不是抓包、解密或内容还原。classic pcap 的
  magic、全局头与记录校验、统计口径保持原样。`v2.48.0` 起文件还可为单层
  gzip 压缩的 classic pcap 或 pcapng（见下文 gzip 子节）。
- 支持链路封装：Ethernet（含最多两层常见 802.1Q/QinQ 标签）、Linux cooked
  SLL/SLL2、BSD null/loopback（IPv4/IPv6 地址族）和 raw IP（link type
  12/101/228/229）。其他链路类型在读取记录前拒绝。未知以太类型、ARP 和非
  TCP/UDP 协议计入忽略，不会猜测其内容。
- 支持 IPv4 和基本 IPv6 扩展头链（逐跳、目标选项、路由、AH）；IP 分片
  （IPv4 带 MF 或非零偏移、IPv6 Fragment 头）整包跳过，不从第一片推算
  数据报长度。IPv6 jumbogram、未知扩展头和过短/不一致的头部计入忽略。
  TCP/UDP 端口和头部长度必须自洽；ICMP 等其他协议不进入流表。
- 记录声明的 captured length 大于 original length、captured length 超过
  1 MiB、时间戳不合法或记录头/数据被截断，均返回错误，不静默修补。
  `original_len > captured_len` 的 snaplen 截断记录计入
  `truncated_packets` 并跳过流分析，其原始线上字节仍计入全局 `wire_bytes`。
- 默认最多 1,000,000 条记录、65,536 个不同单向流；可通过 `-max-packets`
  和 `-max-flows` 调低/调高，硬上限为 10,000,000 条和 262,144 个流。
  到达任一限制立即报错，不输出部分报告。内存与保留的样本数随记录数线性
  增长；这个诊断工具面向隔离实验的有限捕获，不承诺处理任意大文件或实时
  线速。它不写 pcap，因此没有防火墙绕过、协议欺骗或流量识别能力。

### gzip 压缩文件输入（`v2.48.0`，实验性）

- `traffic-report -pcap FILE` 与 `traffic-compare -baseline FILE -candidate FILE`
  从 `v2.48.0` 起，文件开头两字节为 gzip magic `1f 8b` 时先做 gzip 解压，再把
  解压字节交给 `v2.47.0` 的 classic pcap/pcapng 解析器。是否压缩只按文件内容
  判断，不看 `.gz` 等扩展名；普通 classic pcap/pcapng 文件不经过 gzip 路径，
  名为 `.gz` 的未压缩捕获仍按原格式读取。只支持单层 gzip（gzip 内再套 gzip
  会在捕获 magic 处报格式错误）；不支持 zip、xz、bzip2、zstd，也不自动调用
  外部解压工具。
- 解压是流式的，不在内存中保留完整捕获。gzip member 头中的 Name、Comment、
  Extra、ModTime、OS 等元数据只由标准库解析后忽略，不进入 JSON、文本输出或
  诊断定位；多个串联 gzip member 按 RFC 1952 视为同一条连续解压字节流，只有
  其整体构成一条有效捕获时才是有效输入。
- gzip 校验和与长度 trailer 在读至流末尾时验证。无效 gzip 头、损坏的校验和
  或长度、截断 member、有效 member 后的尾随非 gzip 垃圾、空解压载荷，以及
  解压后不是受支持捕获的内容均返回非零错误，不输出部分报告，不静默截断、
  补零或跳过损坏段。`traffic-compare` 对两侧分别判断 raw/gzip，可任意混用；
  错误仍保留 `baseline` / `candidate` 归属。
- gzip 解压字节预算固定为 4 GiB（`4,294,967,296` 字节）：恰好在预算处结束且
  校验有效的捕获仍可分析，再多 1 个解压字节即报解压上限错误，不会把超限当作
  正常 EOF。该预算独立于 `-max-packets` / `-max-flows`，也不同于单包 1 MiB
  与 pcapng 块 16 MiB 的限制；调高记录或流限额不会放宽它。未压缩输入不经过
  该解压预算。预算约束的是交给解析器的解压字节量，不承诺解压 4 GiB 一定很快，
  也不是通用沙箱、CPU 配额或内存隔离。
- 两个命令的输出、JSON schema 与统计口径不因压缩而改变，也不回显输入是否
  为 gzip。解压既不是加密也不是脱敏，不会让上游敏感元数据变得不敏感；gzip
  只是一层压缩，不是混淆、加密或抗探测。自动化验收只使用合成的小型 gzip
  夹具验证头元数据忽略、多 member、raw/gzip 混用与拒绝边界，不代表真实抓包、
  抗解压炸弹压测或第三方抓包工具兼容性认证。

### pcapng 输入（`v2.47.0`，实验性）

- `traffic-report` 与 `traffic-compare` 从 `v2.47.0` 起也接受 pcapng。解析器
  按前四字节 magic `0a0d0d0a` 识别 pcapng，不依赖扩展名；classic pcap 路径、
  JSON schema 与统计口径不变。pcapng 仍只在本机读取，不抓包、不解密、不执行
  内容，也不建立网络连接。
- 支持 Section Header Block（`0x0A0D0D0A`）、Interface Description Block
  （`0x00000001`）、Enhanced Packet Block（`0x00000006`）和已废弃但仍可能
  出现在旧捕获中的 Packet Block（`0x00000002`）。每个 section 可声明自己的
  字节序（大端或小端），新 section 重置接口表；同一文件的多个 section 可混合
  字节序。每个包按所属接口的 link type 解析。报告顶层的 `capture.link_type`
  只回显全文件第一个 IDB 的链路类型；不按接口拆分统计，也不校准跨接口或跨
  section 的真实时钟差。
- Interface Description Block 的选项只解释 `if_tsresol`（code 9）和
  `if_tsoffset`（code 14），其余已知或未知选项（例如 `if_name`、
  `opt_comment`）按长度跳过；遇到 `opt_endofopt` 后同块的多余字节忽略。
  缺省 `if_tsresol` 为 `10^-6` 秒（微秒）。支持十进制 `10^-n`（`n` ≤ 19）
  与二进制 `2^-n`（`n` ≤ 63）分辨率；时间戳为 `high<<32 | low`，换算为 Unix
  纳秒，细于 1 纳秒的结果向零截断。`if_tsoffset` 是有符号 64 位秒偏移，加到
  换算后的时间戳上；偏移溢出或加上负偏移后早于 Unix epoch 均报错。
  `if_tzone` 等其它选项不参与计算，也不修正时钟域差异。不同接口的时间戳
  各自换算后直接比较和排序，不保证反映同一真实时刻。
- 每个块的总长度字段必须为 4 的倍数、至少 12 字节且不超过 16 MiB，头尾长度
  必须一致，否则报错。单包 captured length 不得超过 original length 或
  1 MiB；超过即报错。未知块类型（例如名称解析块 NRB、接口统计块 ISB 和
  自定义块）按声明长度整体跳过；跳过不表示校验其内部结构。Simple Packet
  Block（type 3）因不携带时间戳而明确拒绝，可先用抓包工具将其重新导出为
  Enhanced Packet Block 或 classic pcap（例如 `editcap -F pcapng input.pcap`
  或 `editcap -F pcap input.pcapng output.pcap`，本工具不调用这些命令）。
- pcapng 下 `original > captured` 的记录与 classic 相同：计入
  `truncated_packets` 与全局 `wire_bytes`，跳过流分析。无效字节序 magic、
  不支持的 pcapng 主版本（只接受 1）、`if_tsresol` / `if_tsoffset` 选项长度
  错误、未知 interface ID、截断的块或选项、时间戳溢出、负时间戳等均返回
  非零错误，不输出部分报告，不静默修补。每个 section 最多 4096 个 IDB；
  包数与流数沿用 `-max-packets` / `-max-flows` 的同一默认值与硬上限，到达
  任一限制立即报错，不输出部分报告。
- 这是对常见 pcapng 捕获子集的实验性只读支持，不是完整的 pcapng 生态兼容
  声明：不支持抓包、解密、名称解析、接口统计解读、每接口报告或 Simple
  Packet Block，也不保证处理任意第三方扩展块的语义。其隐私边界与 classic
  pcap 相同：只减少输出字段，不代表抓包文件本身已脱敏。

## 统计口径

每个单向流由 `(transport, source, source_port, destination, destination_port)`
确定，因此同一条 TCP 连接的两个方向分别列出。未按双向连接合并，也不根据
端口推断客户端或服务器。流按 `wire_bytes`、包数降序，再按稳定键排序。

- `packets`：该方向进入统计的记录数；`wire_bytes` 使用记录声明的原始
  线上长度（classic pcap 的 original length 或 pcapng 数据包的原始长度），
  可能含 padding/FCS 等链路级字节。`payload_bytes` 使用 IP 声明
  的总长度减去 IP 头和 TCP/UDP 头，包含加密后的 TCP 载荷或 UDP 载荷；
  它不是应用明文量、LC 帧数、整形填充量或计费额。
- `wire_length`、`payload_length` 以字节为单位；`inter_packet_gaps_ns`
  以纳秒为单位，只计算同一方向相邻且时间不倒退的记录的到达间隔。首个包
  没有间隔；时间倒退计入 `out_of_order`，不生成负间隔，也不回拨已见最大
  时间戳。零间隔是合法样本。只反映捕获点看到的时间，不能当作应用层精确
  发送时刻、RTT 或丢包率。
- 每个分布包含 `samples/min/max/mean/p50/p90/p99`；均值是普通算术平均，
  分位数是 nearest-rank（排序后第 `ceil(p/100 × samples)` 个，向下取整
  为下标）。空样本集所有字段为零。忽略包不计入任一流分布。
- 全局时间戳是所读记录换算后的最小/最大 Unix 纳秒时间戳之差，包含被忽略/
  截断记录；`duration_ns` 不是流量活跃时长，也不是性能延迟。JSON 中
  `first_timestamp_ns` 相对 Unix epoch（随抓包时钟与接口声明的偏移），只是
  输入值，不能用于定位用户。

JSON 字段示例（数值仅示意）：

```json
{
  "schema": "lc-traffic-report/v1",
  "capture": {
    "link_type": 1,
    "packets": 3,
    "analyzed_packets": 2,
    "ignored_packets": 0,
    "truncated_packets": 0,
    "fragment_packets": 1,
    "wire_bytes": 416,
    "first_timestamp_ns": 1000000000,
    "last_timestamp_ns": 1025000000,
    "duration_ns": 25000000
  },
  "flows": [
    {
      "transport": "tcp",
      "source": "192.0.2.10",
      "destination": "198.51.100.8",
      "source_port": 41234,
      "destination_port": 443,
      "packets": 2,
      "wire_bytes": 310,
      "payload_bytes": 200,
      "wire_length": {"samples": 2, "min": 100, "max": 210, "mean": 155, "p50": 100, "p90": 210, "p99": 210},
      "payload_length": {"samples": 2, "min": 40, "max": 160, "mean": 100, "p50": 40, "p90": 160, "p99": 160},
      "inter_packet_gaps_ns": {"samples": 1, "min": 25000000, "max": 25000000, "mean": 25000000, "p50": 25000000, "p90": 25000000, "p99": 25000000},
      "out_of_order": 0
    }
  ]
}
```

## 隐私、兼容性与边界

报告不含载荷内容或 MAC 地址，但源/目的 IP、端口、包长和时间戳是元数据，
可能仍能识别设备、实验时间和网络路径。JSON/文本报告应按受保护诊断数据处理；
本工具不匿名化、不提供保留期限、访问控制或加密。上游 pcap/pcapng 或承载它们
的 gzip 文件仍是更敏感的原始材料。命令是纯本地读取器，没有在线遥测、自动上传或对现有配置/
传输的修改。

此增量只提供可重复的观测口径，不改变 LC-1 线协议、握手、加密、填充、抖动、
QUIC 信封、fleet、配额或面板；`lc://`/`lc1://` 格式不变。它不能说明两个
分布来自同一应用，也不能证明抗封锁、抗分类、性能提升或“强随机”。真实
pcap/pcapng 驱动的参数评估、对照组设计、LC-REALITY 兼容子集和独立审计均
未由本工具交付。自动化验收仅用合成的 pcap/pcapng 夹具验证字节序、链路封装、
过滤、统计、pcapng 块/选项/时间戳解析、与 classic 报告的一致性、gzip 输入与
解压上限及拒绝边界；
未声称在真实浏览器或真实受限网络抓包拟合。

## 离线比较：`lc traffic-compare`（v2.28.0，实验性）

`v2.16.0` 的 `traffic-report` 面向单个捕获给出每流明细。`v2.28.0` 在同一
只读解析器上增加第二个离线诊断命令：比较两份捕获的包长与单向流内到达间隔
的**量化分布**，用总体变差距离（total variation distance，TV）给出一个
无阈值描述量；`v2.47.0` 起该解析器同时接受 classic pcap 与 pcapng，`v2.48.0`
起文件还可为 gzip 压缩，两条
命令共享同一支持范围。它不是流量分类器、统计假设检验、自动调参器或
“看起来像目标应用”的结论；执行比较不发送、生成、修改或执行任何抓包。

```sh
lc traffic-compare -baseline baseline.pcap -candidate candidate.pcap
lc traffic-compare -baseline baseline.pcap -candidate candidate.pcap -json > comparison.json
lc traffic-compare -baseline baseline.pcap -candidate candidate.pcap -max-packets 100000 -max-flows 4096
```

`-baseline` 与 `-candidate` 都必填，不接受额外位置参数。`-json` 使用独立
schema `lc-traffic-compare/v1`；省略时输出文本。与 `traffic-report` 一样，
两份输入各自可以是 classic pcap、pcapng 或它们的单层 gzip 文件（可混用），共享前述字节序、时间戳
分辨率/偏移、链路封装、接口表、未知块跳过、IP/TCP/UDP 过滤、截断与分片口径，
不依赖 libpcap。两侧各自按自己的捕获格式与接口声明换算时间戳与链路类型；
`baseline` / `candidate` 回显各自首个 IDB 或 classic 全局头的 `link_type`，
不要求两份文件链路类型相同。两个捕获分别使用同一组 `-max-packets` /
`-max-flows` 给定或默认上限；任一解析、限额或读取错误立即返回非零错误，
不写出部分比较。标准输出由调用者自行重定向，不写文件。

### 三个指标

| JSON 字段 | 样本单位与来源 |
| --- | --- |
| `wire_length` | 字节；每个被分析包贡献一次，取记录声明的原始线上长度（classic pcap 或 pcapng）。 |
| `payload_length` | 字节；每个被分析包贡献一次，取 IP 总长度减 IP 头和 TCP/UDP 头，口径与同名报告字段相同。 |
| `inter_packet_gaps_ns` | 纳秒；同一单向流内相邻且时间不倒退的记录，口径与报告的间隙字段相同。每个流的首个包没有间隙；乱序记录不计间隙；零间隔合法。 |

每个捕获的三个指标各有一组固定 2101 个整数桶的计数；比较结果不输出原始
样本序列。非负整数 `v < 2048` 单独成桶，`v >= 2048` 落入
`2048 + floor(log2(v)) - 11` 号桶（从 0 开始编号），即每个二次幂区间共享
一个桶。例如 2047、2048 各自精确分桶，4095 与 2048 同桶，4096 高一个桶，
`uint64` 最大值落入最后一个桶。桶以样本单位解释；wire 与 payload 即使
数值相同也分别统计，不能被解释为同一种物理事件。阈值量化会丢失同桶样本的
差异，桶边界上的单个字节差别可能产生跳变，TV 不保留距离大小成比例的物理
含义。

设 baseline 与 candidate 在桶 `i` 的计数分别为 `a_i`、`b_i`，总样本数分别
为 `A`、`B`。当两边都有样本时：

```text
TV = (1 / (2 * A * B)) * sum_i |a_i * B - b_i * A|
```

计数交叉乘积与差值和用 `uint64` 整数运算，再转换为浮点结果。TV 范围为
`[0, 1]`，只由两边的归一化桶比例决定，不受两份捕获包数或持续时间不同
直接影响：`0` 表示同一组非空桶上的比例完全一致，`1` 表示两边非空桶完全
不相交。比例相同但样本量成倍增加仍为 `0`；稀疏样本容易得到极端值。任一边
该指标没有样本时，JSON 不写 `total_variation`（省略而非 `null`），仍报告
两边样本计数；文本输出 `unavailable`。例如两边各只有一条合法包时，包长
指标仍可比较，但每流都没有相邻间隙，间隙指标不可用。

`baseline_samples` / `candidate_samples` 是各侧进入对应直方图的样本数；它们
可能不同。报告还回显各捕获原有的聚合记录数、线上字节数、时间跨度等统计，
不是两份捕获逐包对齐或配对。JSON 不包含逐流地址/端口列表、包内容或原始
样本序列，但保留聚合时间戳和大小，仍是可能识别实验的元数据；不能当作已
匿名化发布物。

下面是相同两包流量、仅改变 candidate 第二个包有效载荷长度的示意（不是实测
结果）：

```json
{
  "schema": "lc-traffic-compare/v1",
  "baseline": {
    "link_type": 1, "packets": 2, "analyzed_packets": 2, "ignored_packets": 0,
    "truncated_packets": 0, "fragment_packets": 0, "wire_bytes": 138,
    "first_timestamp_ns": 10000000000, "last_timestamp_ns": 10500000000, "duration_ns": 500000000
  },
  "candidate": {
    "link_type": 1, "packets": 2, "analyzed_packets": 2, "ignored_packets": 0,
    "truncated_packets": 0, "fragment_packets": 0, "wire_bytes": 148,
    "first_timestamp_ns": 10000000000, "last_timestamp_ns": 10500000000, "duration_ns": 500000000
  },
  "wire_length": {"baseline_samples": 2, "candidate_samples": 2, "total_variation": 0.5},
  "payload_length": {"baseline_samples": 2, "candidate_samples": 2, "total_variation": 0.5},
  "inter_packet_gaps_ns": {"baseline_samples": 1, "candidate_samples": 1, "total_variation": 0}
}
```

此增量不收集真实目标网站、浏览器或受限网络的标注数据，不评估 TV 对某类
观察者的检测能力，也没有显著性、置信区间或通过/失败阈值。它不把 TV 数值
回流到任何发送参数；不能据此宣称“强随机”、拟合完成、抗分类或抗封锁。
后续仍需独立设计对照组、真实捕获拟合和审计，尤其需要把采样/捕获点偏差
与实现差异分开。基于合成夹具的自动化只证明列出的分桶、算术、输出、限额与
错误传播边界。`v2.47.0` 的 pcapng 读取扩展与 `v2.48.0` 的 gzip 文件读取扩展
只改变离线输入格式支持，不改变上述分桶、TV、限额或结论边界；gzip 解压预算
只约束文件入口的解压字节量，不改变捕获口径、统计结果或抗探测结论边界。
