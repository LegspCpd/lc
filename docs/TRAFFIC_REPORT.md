# 离线流量元数据报告（v2.16.0，实验性诊断）

`lc traffic-report` 读取已经捕获的 **classic pcap** 文件，输出 TCP/UDP
单向流的长度和到达间隔描述统计。它是整形实验的离线分析工具，不是抓包器、
流量生成器、浏览器仿真器或抗探测证明；不读取业务内容，不执行其中数据，也
不建立网络连接。没有真实浏览器捕获拟合或独立审计结论。

## 使用

```sh
lc traffic-report -pcap capture.pcap
lc traffic-report -pcap capture.pcap -json > report.json
lc traffic-report -pcap capture.pcap -max-packets 100000 -max-flows 4096
```

`-json` 输出 `lc-traffic-report/v1` schema；省略时输出便于终端查看的文本。
`-pcap` 必填，不接受额外位置参数。命令只读输入，不写抓包或报告文件，标准
输出由调用者自行重定向。工具不要求 root；在隔离实验环境中抓包后，可以把
文件交给 `lc`。Linux/Android 的 `lc` 二进制包含此离线命令，不依赖 libpcap。

## 输入与资源边界

- 输入是 classic pcap（微秒/纳秒、大端/小端），不是 pcapng。遇到 pcapng
  magic 明确报错，可先在隔离分析机用抓包工具导出 classic pcap，例如
  `editcap -F pcap input.pcapng capture.pcap`。本工具本身不调用该命令。
- 支持链路封装：Ethernet（含最多两层常见 802.1Q/QinQ 标签）、Linux cooked
  SLL/SLL2、BSD null/loopback（IPv4/IPv6 地址族）和 raw IP（link type
  12/101/228/229）。其他链路类型在读取记录前拒绝。未知以太类型、ARP 和非
  TCP/UDP 协议计入忽略，不会猜测其内容。
- 支持 IPv4 和基本 IPv6 扩展头链（逐跳、目标选项、路由、AH）；IP 分片
  （IPv4 带 MF 或非零偏移、IPv6 Fragment 头）整包跳过，不从第一片推算
  数据报长度。IPv6 jumbogram、未知扩展头和过短/不一致的头部计入忽略。
  TCP/UDP 端口和头部长度必须自洽；ICMP 等其他协议不进入流表。
- pcap 记录声明的 captured length 大于 original length、captured length
  超过 1 MiB、时间分数不合法或记录头/数据被截断，均返回错误，不静默修补。
  `original_len > captured_len` 的 snaplen 截断记录计入
  `truncated_packets` 并跳过流分析，其原始线上字节仍计入全局 `wire_bytes`。
- 默认最多 1,000,000 条记录、65,536 个不同单向流；可通过 `-max-packets`
  和 `-max-flows` 调低/调高，硬上限为 10,000,000 条和 262,144 个流。
  到达任一限制立即报错，不输出部分报告。内存与保留的样本数随记录数线性
  增长；这个诊断工具面向隔离实验的有限捕获，不承诺处理任意大文件或实时
  线速。它不写 pcap，因此没有防火墙绕过、协议欺骗或流量识别能力。

## 统计口径

每个单向流由 `(transport, source, source_port, destination, destination_port)`
确定，因此同一条 TCP 连接的两个方向分别列出。未按双向连接合并，也不根据
端口推断客户端或服务器。流按 `wire_bytes`、包数降序，再按稳定键排序。

- `packets`：该方向进入统计的记录数；`wire_bytes` 使用 pcap 声明的原始
  线上长度，可能含 padding/FCS 等链路级字节。`payload_bytes` 使用 IP 声明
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
- 全局时间戳是所读记录的最小/最大 pcap 时间戳之差，包含被忽略/截断记录；
  `duration_ns` 不是流量活跃时长，也不是性能延迟。JSON 中 `first_timestamp_ns`
  相对 Unix epoch（随抓包时钟），只是输入值，不能用于定位用户。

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
本工具不匿名化、不提供保留期限、访问控制或加密。上游 pcap 仍是更敏感的原始
材料。命令是纯本地读取器，没有在线遥测、自动上传或对现有配置/传输的修改。

此增量只提供可重复的观测口径，不改变 LC-1 线协议、握手、加密、填充、抖动、
QUIC 信封、fleet、配额或面板；`lc://`/`lc1://` 格式不变。它不能说明两个
分布来自同一应用，也不能证明抗封锁、抗分类、性能提升或“强随机”。真实
pcap 驱动的参数评估、对照组设计、LC-REALITY 兼容子集和独立审计均未由本
工具交付。自动化验收仅用合成的 pcap 夹具验证字节序、链路封装、过滤、统计
和拒绝边界；未声称在真实浏览器或真实受限网络抓包拟合。
