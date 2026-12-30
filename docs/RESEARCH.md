# 调研笔记：隧道、原生加密与流量形态

本笔记服务于本仓库的 LC-1 参考实现：先说明常见方案各自在解决什么问题，再对照
本实现哪些已经做到、哪些没有做、哪些需要实测。它是工程层面的设计背景，不是
对这些项目的基准评测，也不构成“无法被识别/无法被阻断”的结论。协议资料以文末
列出的官方仓库、项目文档和 RFC 为准；项目资料查阅于 2026-12-28，GFW 测量文献
与安装器资料查阅于 2026-12-29，项目状态可能变化。第 6 节只报告论文作者在其
数据集和实验环境中的发现，**不是**本仓库对 GFW 当前行为的复现，也不是对
LC-1 的检测或抗检测结论。

## 1. 比较维度

只看“有没有加密”不足以区分这些系统，至少应分开看：

1. **承载层**：直接 TCP/UDP 自定义协议，还是真实 TLS、QUIC、HTTP/2、HTTP/3。
2. **多路复用**：一条底层连接上是否承载多条独立对象流；每条流自己的关闭、流量
   控制与失败会不会拖累其他流。
3. **握手与身份**：预共享密码、长期公钥签名、临时 DH、证书 PKI；是否前向保密；
   防重放依赖什么状态。
4. **可观测形态**：TLS 指纹、ALPN、证书、HTTP 头、包长/方向/时序、首个数据包
   对称性、有没有明显固定大小记录；这与密码学强度是两回事。
5. **对主动探测的反应**：无秘密的探测者看到的究竟是目标网站、可配置的反代网站，
   还是协议自身的错误/占位页。
6. **失败与性能**：TCP 上的丢包重传、TCP-over-TCP、队头阻塞、UDP QoS、单核
   加解密、每个对象流的窗口和调度。

## 2. 几类代表方案

### 2.1 AnyTLS：原生 TLS 上的会话复用与填充

AnyTLS 项目把它要解决的问题表述为传统代理常见两件事：在 TLS 里面再套 TLS
（TLS-in-TLS）带来的可识别嵌套特征，以及单条 TCP 连接复用不当时出现的队头
阻塞等问题。它的思路是直接以 TLS 会话为复用边界，并在会话中提供可配置的填充
策略，使记录长短的分布不必直接等于应用写入的长短。项目同时提供客户端/服务器
实现，部署仍需要自己的域名和服务器证书。

对本项目的启发：

- “真实 TLS 终止在代理端点，再在 TLS 内做流复用”可以避免再生成一层完整 TLS
  握手；本实现的 HTTP/2 与 LC-1 都在同一条外层 TLS 内。
- 固定把每个帧补到某个桶只是最基础的尺寸整形，不能等价于 AnyTLS 的填充策略，
  更不能消除时序和方向特征。`v2.4.0` 增加可选的整记录随机额外分桶和静默期
  CHAFF，但只是粗粒度掩护；仍没有内容自适应填充、下载/上传不同策略、恒定
  速率调度或可协商填充表。
- 本实现也没有 AnyTLS 的生态积累、多年对抗观察或性能验证；不能仅因都“在 TLS
  上复用”就认为抗审查性质相同。

参考：[anytls/anytls-go](https://github.com/anytls/anytls-go)。

### 2.2 REALITY：借用真实目标站点的 TLS 身份

REALITY 面向的是“服务器没有自己的域名/证书，或想让探测者看到真实网站”的场景。
它依赖 TLS 1.3 和目标站点，设计上让持有正确秘密的客户端与真实目标完成可验证的
握手，而未经授权的主动探测被引导到真实目标，而不是看到一个代理专用的自签证书
或固定错误页。它通常与 Xray 等实现及客户端 TLS 指纹能力一起讨论。

本实现与它的差别是根本性的：

- `lc` 必须有自己可被验证的服务器名和证书；`lc init` 不生成、也不借用证书。
- 未授权请求不会自动回到某个真实热门网站；默认是明确属于本实验配置的占位页/
  404，也可以配置 `cover_upstream` 反向代理到运维者自己的网站。配置一个反代
  不等于获得 REALITY 式的主动探测抵抗，仍受域名、证书、响应差异与部署质量影响。
- 内层有 Ed25519 双向认证和流量密钥，但外层 TLS 仍是普通 Go `crypto/tls` 栈，
  没有浏览器指纹拟态或 REALITY 式握手伪装。

参考：[XTLS/REALITY](https://github.com/XTLS/REALITY)、
[XTLS/Xray-core](https://github.com/XTLS/Xray-core)。

### 2.3 QUIC 系：TUIC、Hysteria 2 等

QUIC（RFC 9000）把传输握手、加密和流多路复用放在 UDP 上。TUIC 是直接基于 QUIC
的代理协议，强调简单的流映射；Hysteria 2 同样以 QUIC 为基础，并在项目文档中
讨论弱网、带宽与伪装等目标。“QUIC 加密了传输”不等于路径观察者看不到任何
握手元数据：Initial 包使用可由观察者从可见字段推导的初始密钥，USENIX
Security 2025 的 GFW 测量还专门研究了基于 QUIC SNI 的阻断（见第 6 节）。
QUIC 系和“TCP 上 TLS + HTTP/2 + 自定义复用”的取舍不同。`v2.9.0` 已增加
基于 quic-go 的可选 LC-1 QUIC/UDP 载体，但依旧是在一条可靠双向流里跑 LC-1，
并非改编 Hysteria2/TUIC，也没有同条件性能测量：

| 维度 | QUIC 系 | 本实现 |
| --- | --- | --- |
| 承载 | UDP，必须允许相应出站流量 | 默认/此前为 TCP 上的 TLS；`v2.9.0` 可另选 UDP 上的 QUIC，仍需允许 UDP |
| 丢包 | 原生 QUIC 协议可独立调度流与重传；是否使用/调优 DATAGRAM 取决于代理实现 | 四种 TCP 载体共用一条 TCP/HTTP2 会话；QUIC 载体的 LC-1 流与默认 UDP 关联共用可靠双向流，外层重传与保序仍可能阻塞整条 LC 会话；`v2.25.0` 仅可显式 opt-in 不可靠 UDP 原生数据报 |
| UDP 代理 | 可按实现映射到 QUIC 流或数据报；原生数据报不受流保序阻塞 | 默认 SOCKS UDP 仍装进 LC-1 可靠有序记录；`v2.25.0` 可两端显式 opt-in RFC 9221 DATAGRAM，避免该关联按流重传，但没有原生调度/拥塞调优或性能保证，TCP 与默认路径不变 |
| 网络现实 | UDP 限速、阻断、NAT 映射/超时、运营商 QoS 都会影响体验 | 两条传输路径都要面对相应限制；TLS/QUIC 握手元数据和自定义流量行为仍可成为检测面 |
| 工程实现 | 专有实现常带已调优的拥塞控制、0-RTT、原生 QUIC 流/数据报调度 | 五种载体没有自有拥塞控制或丢包恢复；QUIC 直接复用 quic-go v0.59.0 的通用可靠流，不能用库的存在替代与原生代理的实测比较 |

“UDP 更快”或“TCP 一定被识别”都不是可脱离网络的定律。没有对相同线路、相同
丢包率、相同并发负载做测量，本项目不声称优于或劣于任一 QUIC 实现。与 TUIC
相比，本实现也没有 0-RTT、Hysteria 式原生 QUIC 流/数据报调度、带宽配额或
自己的拥塞控制调优；`v2.25.0` 的 RFC 9221 选项只是把 UDP 关联交给不可靠数据报，
依赖 quic-go 提供的路径能力。QUIC 载体的正确性测试只能证明握手、认证、
流/UDP 回显等工程行为，
不能证明抗封锁或性能优势。

参考：[EAimTY/tuic](https://github.com/EAimTY/tuic)、
[Hysteria 2 文档](https://hysteria.network/docs/)、[RFC 9000](https://www.rfc-editor.org/rfc/rfc9000.html)。

### 2.4 标准化方向：HTTP CONNECT / MASQUE

MASQUE 把 UDP、IP 等负载放入 HTTP 语义，在现代 HTTP 多路复用上做代理。例如
RFC 9298 定义通过 HTTP 扩展 CONNECT 代理 UDP，RFC 9484 定义 CONNECT-IP；QUIC
还有 RFC 9221 的 DATAGRAM 扩展，适合不愿把每个数据报都变成可靠流的场景。
naiveproxy 等项目则强调借助 Chromium 网络栈，使 HTTP/2、HTTP/3 与填充行为更接近
真实浏览器流量。

本实现**不是** MASQUE 或 naiveproxy 的兼容实现：

- 外层是在 HTTP/2 POST 正文里传输自定义记录，不是 HTTP 扩展 CONNECT；不与
  标准代理、浏览器或其它代理软件互操作。
- 本实现在 HTTP/2 上以可靠的字节流 API 承载内部流，UDP 是尽力而为语义但不是
  原生 QUIC DATAGRAM；HTTP/2 层没有 WebTransport、HTTP/3 或 DATAGRAM。
  `v2.9.0` 的 QUIC 载体使用专用 ALPN 和一条可靠双向流承载 LC-1；它不是 HTTP/3
  或 WebTransport。`v2.25.0` 起仅在同一 lc QUIC 连接上可选 RFC 9221
  DATAGRAM，且必须两端显式开启。
- 复用 Go 标准库的 HTTP/2 得到成熟的基础传输；但 Go 的 HTTP/2 设置、帧调度与
  Chromium 的浏览器指纹不是一回事，自定义 `lc/1` 头、固定路径和二进制记录也
  不会被误认为普通网页浏览。

参考：[RFC 9298](https://www.rfc-editor.org/rfc/rfc9298.html)、
[RFC 9484](https://www.rfc-editor.org/rfc/rfc9484.html)、
[RFC 9221](https://www.rfc-editor.org/rfc/rfc9221.html)、
[klzgrad/naiveproxy](https://github.com/klzgrad/naiveproxy)。

### 2.5 轻量加密代理与 VPN 的边界

- **Shadowsocks 类**通常以共享密钥直接认证并加密 TCP/UDP，设计薄、部署轻，
  部分实现可加 OBFS/插件；它本身不应被描述为浏览器 TLS。本实现则把证书、在线
  票据、内层公钥握手、复用和 SOCKS5 都放进同一个程序，代码与状态更多。
- **Trojan 类**同样使用真实 TLS/HTTPS 并带口令认证，典型部署把无效请求落回
  真实 Web 服务；仅“长得像 HTTPS”不表示具备 REALITY 的主动探测处理。本实现
  的票据是短时签名而不是长期口令，外层下面还固定了服务器 Ed25519 身份。
- **WireGuard 等 VPN**以网络层加密隧道为目标（例如 UDP 上的 Noise 握手、固定
  peer 公钥），不是 SOCKS 代理协议，也不以“像某个 HTTPS 网站”为目标。本实现
  是应用层的 TCP/UDP 中继，不接管路由或网卡。

这里只做架构定位，不展开所有实现分支；任何一类中具体产品的抗封锁能力都取决
于实现细节与部署，不能从协议名字推出。

## 3. 本实现的包长、时序与首包特征

> 下列原始静态分析保留作基线。当前 `main` 新模板启用 `browser` 启发式档，
> 首个真实帧前可发 1..3 条随机长度认证 `CHAFF`，每记录随机加长上限增至 12 桶，
> 真实写前有 0..4 ms 抽样抖动，空闲时一次 1..3 条最长 2048 字节的 `CHAFF`。
> 这仍**不是**用浏览器抓包拟合、未改变固定握手尺寸或外层 HTTP/2 调度，也不
> 构成抗分类实测结论；旧配置的 `legacy` 行为仍符合下列基线。

以下是静态推导，不是抓包测量。外层 TLS 1.3、HTTP/2 DATA、TCP 分段还会再增加
头、拆分或合并，实际 `pcap` 必须以后续实测为准。

- 内部握手消息是固定 169 字节 Hello；服务器先回 206 字节（Hello+Finished），
  客户端再回 37 字节 Finished。之后才有业务数据。这个固定长度序列很容易与
  “普通浏览器打开网页”的 ClientHello/证书/HTML 大小分布区分；本实现没有在
  这些阶段填充到通用 TLS 记录大小。
- 完成握手后的每个 LC-1 记录，载荷先补齐到 256 字节倍数，密文再加 16 字节
  GCM 标签与 4 字节长度前缀。因此最小记录是 276 字节。`v2.4.0` 的
  `padding_blocks>0` 可为每条记录随机再追加 0..N 个 256 字节认证零块（受最大
  记录尺寸截断），因此长度落入多个分桶而非单一桶，但仍由应用的记录大小和时间
  驱动，且最大负载无追加空间。一个本地 `write(1)`
  不保证对应一个外层 TLS 记录或一个 TCP 包：HTTP/2 写调度、TLS 缓冲、TCP
  Nagle/延迟 ACK、路径 MTU 都会重组。
- 外层 HTTP/2 自身有 SETTINGS、WINDOW_UPDATE、HEADERS 等控制帧；本地 Go
  HTTP/2 库决定它们的数量和时机，本实现无法像浏览器栈那样调整所有细节。
  内层另有一套每流信用，只控制 `DATA` 载荷，不会把内层帧边界暴露成真实的
  HTTP/2 流边界。
- 每个新会话都做一次带证书的外层 TLS、HTTP/2、短期票据、内层 X25519+双方
  Ed25519 握手；票据描述里附带新 nonce，不能把一条会话的密文记录搬到另一条。
  多次请求可能在已有会话内复用，形成突发，也可能触发新会话。开启
  `idle_cover_ms` 后，两个端点可各自在静默达到随机阈值时发送已认证的 CHAFF；
  真实写会重置计时，活跃突发期间不追加。它不能消除活跃突发、上下行比例或
  连接节奏，空闲时也非恒定速率，目前没有独立统计或经过流量分类器评估。
- 外层是 `POST /lc/v1/stream`，Authorization 形如 `LC1 <ticket>`，正文是二进制
  记录。若前置 CDN/反向代理记录请求元数据，这些元数据不是端到端加密的；
  部署者必须把它们纳入信任边界。

## 4. 协议特性与潜在风险清单

| 项目 | 当前状态 | 含义 |
| --- | --- | --- |
| 外层真实 HTTPS | 已实现，TLS 最低 1.3、HTTP/2 | 证书校验依赖系统根或 `ca_file` |
| 外层票据 | Ed25519、±90 s、nonce 缓存 | 仅单进程内存；集群/重启后不共享 |
| 内层认证 | 固定服务器公钥 + 允许列表 + 双方签名 | 会话密钥前向保密；没有身份隐私承诺 |
| 记录加密 | 两个方向独立 AES-256-GCM | 失败关闭整条会话；没有单独密钥更新消息 |
| TCP 复用 | HTTP/2 上多流 + 256 KiB 每流信用 + 16 KiB 写分块 | 一条外层 TCP 受损可影响多流 |
| UDP | SOCKS5 UDP ASSOCIATE、FRAG=0、无重传 | 尽力而为，不是透明 IP 隧道 |
| 主动探测伪装 | 默认占位页或可选普通反代 | 不等价于 REALITY/Trojan 式真实站点回退 |
| 指纹与流量整形 | uTLS 六档 ClientHello；可选整记录随机额外分桶与静态随机空闲 CHAFF | 粗粒度、默认关闭；无真实浏览器栈、恒定速率或自适应填充，首次握手/活跃形状仍可区分 |
| 密钥运维 | init 生成静态文件 | 无自动轮换、撤销分发或 HSM 集成 |
| 资源限制 | 帧/信用有界，UDP 队列有界 | 票据缓存按时间清理但无显式条数上限；单会话工作线程/内存未做压力验证 |
| 审计与基准 | 没有第三方审计、没有性能/审查测量 | 适合实验与继续开发，不应默认当作生产安全边界 |

## 5. 值得继续做的实验

1. **正确的基线**：在受控网络分别对直接连接、成熟 TLS 代理与 `lc` 测 RTT、
   吞吐、CPU、内存、丢包 0/1/5% 下的多流公平性；不要只测 loopback。
2. **抓包与统计**：记录 TLS record/HTTP2 DATA/TCP 包长、方向、间隔分布，比较
   交互输入、空闲、网页下载、视频和大上传；评估 256 桶与固定握手暴露了什么。
3. **主动探测矩阵**：从无关网络发送错误票据、错误 SNI、HTTP/1.1、慢速/截断
   请求、正确票据但坏内层消息；对比配置 cover 前后状态码、证书、时延、正文
   与连接状态。默认占位配置应被视为可识别，而不是通过该测试。
4. **填充与调度**：参考 AnyTLS 思路或标准化 MASQUE，研究可协商、不可无限放大的
   填充；在已有 LC-1 QUIC 载体上研究 DATAGRAM 或 HTTP/3，并与原生 Hysteria2/
   TUIC 或当前可靠流实现做同条件比较。
5. **正式验证**：对握手、Finished、重放、记录序号/窗口边界与失败状态机写状态
   模型测试；条件允许时请独立密码学/协议审计，再谈生产部署。

## 6. GFW 测量与规避研究

本节文献均从论文首页核对题名、作者与发表出处，并阅读原文（不只看搜索摘要）。
原文是动态下载到本机临时目录的第三方资料，没有提交进仓库。下表按主题排列，
结论只适用于作者报告的环境；尤其是 GFW 的规则会变化，论文中的检测器也不能
直接当作对 LC-1 的运行结果。

| 研究 | 观察位置与方法 | 论文报告的核心发现 | 与 LC-1 的关系和限度 |
| --- | --- | --- | --- |
| *How China Detects and Blocks Shadowsocks*，IMC 2020 | 对 Shadowsocks 流量的被动特征分析，再对疑似端点做主动探测 | 用每连接起始数据包的长度、熵等筛出疑似连接，再以历史流量重放、变长随机数据等多种探测识别实现；作者也讨论了减少被动泄露与抵抗主动探测的防御 | 提醒“看起来随机”本身可能是特征。LC-1 不是 Shadowsocks，外层有真实 TLS、内层握手也不是 Shadowsocks 密文；这里没有被用来推断 LC-1 可被或不可被检测 |
| *Detecting Probe-resistant Proxies*，NDSS 2020 | 从 10 Gbps 校园 ISP 视点采集的流量及 ZMap 主动扫描；用少量特制连接比较代理与普通主机响应 | 研究 obfs4、Lampshade、Shadowsocks、MTProto、Obfuscated SSH；即使无秘密时不应返回数据，TCP 超时、复位或数据阈值等可观察行为仍可能与普通主机不同；作者随后与实现者改进防御 | LC-1 对无效请求常直接回 cover，而不是保持沉默。该文没有测 LC-1，也不能把“沉默”或“有 cover”任选其一就当成已解决问题；响应码、TLS/HTTP 行为、时序都值得单独审计 |
| *Geneva: Evolving Censorship Evasion Strategies*，CCS 2019 | 自动演化对单个数据包的修改/丢弃/注入/分片等操作，在实验网络和真实审查环境中测试 | 无需目的服务器配合的客户端策略可以演化出来；系统重新发现了已知手法，也找到新变体 | 提供了“客户端包级策略可被自动搜索”的方法论，不是 GFW 专项测量，也不是密码协议；LC-1 没有集成 Geneva，线协议兼容性不能被这种修改想当然保持 |
| *How the Great Firewall of China Detects and Blocks Fully Encrypted Traffic*，USENIX Security 2023 | 在真实分布中观察部署后行为，结合受控实验推断被动检测规则 | 报告自 2021 年末起对全加密代理流量的实时检测；规则涉及常见协议指纹、比特分布、可打印字符的数量/位置等启发式，作者明确表示规则是推断且可能误伤普通流量 | 直接相关于任何“加密后完全不透明”的假设。LC-1 的 TLS 外层、固定握手和粗略分桶不自动消除内层可观察形态；反过来，该文的全加密检测器不能直接当作对 LC-1 的实测结论 |
| *TLS in TLS: Identifying and Circumventing Detection of Encrypted TLS Handshakes*，USENIX Security 2024 | 协议无关的流量分类，研究“代理协议里封装另一层 TLS 握手”留下的指纹；在 ISP 规模流量上评估 | 报道路由中的嵌套 TLS 握手可被指纹识别，随机填充、多层封装甚至部分复用并不自动消除该信号 | LC-1 内层是自定义 X25519/签名握手而不是嵌套 TLS，套用该文的特定检测器并不合适；可迁移的教训是封装层数本身不等于不可区分。本条来自论文题名与原文摘要的谨慎对应，未做 LC-1 分类实验 |
| *Exposing and Circumventing SNI-based QUIC Censorship of the Great Firewall of China*，USENIX Security 2025 | 对 QUIC 握手的被动分析、派生初始保护密钥解密 Initial，以及受控网络实验 | 报告 2024 年起针对部分域名的 QUIC/SNI 阻断，分析阻断位置、部署与规避；说明 QUIC 的实现与可观察握手元数据同样进入审查面 | 对 Hysteria/TUIC 等 UDP/QUIC 方案是直接背景，对纯 TCP 的 LC-1 不是部署检测结果。它不支持“改用 QUIC 就自然隐蔽”的推论 |

### 6.1 对本项目下一步的具体含义

1. **把手上的性质说窄。** LC-1 已有的是真实 TLS 1.3、双向身份认证、票据
   防重放、逐记录 AEAD、有界复用与粗略长度分桶；没有证据表明这些性质叠加后
   能躲过被动分类或主动确认。固定握手字节数、Go TLS/HTTP2 协议栈、路径及
   cover 的可区分性，都应作为可观察面单独记录，而不是用“有加密”一句带过。
2. **主动探测测试要同时看“回什么”和“怎么回”。** 默认占位页、404、错误
   票据、错误 SNI、半截 POST、有效票据但坏内层帧均应进入同一探测矩阵，
   记录证书、状态行、头、正文、RST/FIN、超时与包数。NDSS 2020 的启发是：
   被拒绝的方式本身也能成为特征，所以静默、统一错误页或反代都不应未经验证
   就宣称抵抗主动探测。
3. **区分被动分类、主动确认和集体封禁。** 首包指纹、周期性流量分类、对
   服务端点主动探测、按 IP/端口/SNI 封禁是不同观测手段；一次 TLS 握手成功、
   一次浏览器能打开 cover、或单元测试全绿并不意味着其中任一项已通过。
4. **不做真网攻击性测量的替代。** 本节的工程实验可以继续停留在仓库控制的
   回环与 CI 环境，先建立可重复基线和失败样本。现实网络测量需要另行设计
   对照、伦理审查、样本量与变更记录，并受当地法律和网络条款约束；当前仓库
   不包含这类测量结果。

## 7. 参考资料

### 7.1 GFW 测量、规避与主动探测

- *How China Detects and Blocks Shadowsocks*，IMC 2020，
  DOI [10.1145/3419394.3423644](https://doi.org/10.1145/3419394.3423644)；
  [论文页面](https://gfw.report/publications/imc20/en/)，
  [原文 PDF](https://gfw.report/publications/imc20/data/paper/shadowsocks.pdf)。
- *Detecting Probe-resistant Proxies*，Sergey Frolov、Jack Wampler、Eric Wustrow，
  NDSS 2020，DOI [10.14722/ndss.2020.23087](https://doi.org/10.14722/ndss.2020.23087)。
- *Geneva: Evolving Censorship Evasion Strategies*，Kevin Bock、George Hughey、
  Xiao Qiang、Dave Levin，CCS 2019，
  DOI [10.1145/3319535.3363189](https://doi.org/10.1145/3319535.3363189)，
  [原文 PDF](https://geneva.cs.umd.edu/papers/geneva_ccs19.pdf)。
- *How the Great Firewall of China Detects and Blocks Fully Encrypted Traffic*，
  Mingshi Wu 等，USENIX Security 2023，
  [论文页面](https://www.usenix.org/conference/usenixsecurity23/presentation/wu-mingshi)，
  [原文 PDF](https://www.usenix.org/system/files/usenixsecurity23-wu-mingshi.pdf)。
- *TLS in TLS: Identifying and Circumventing Detection of Encrypted TLS
  Handshakes*，Diwen Xue、Michalis Kallitsis、Amir Houmansadr、Roya Ensafi，
  USENIX Security 2024，
  [原文 PDF](https://www.usenix.org/system/files/usenixsecurity24-xue-fingerprinting.pdf)。
- *Exposing and Circumventing SNI-based QUIC Censorship of the Great Firewall
  of China*，Ali Zohaib 等，USENIX Security 2025，
  [原文 PDF](https://www.usenix.org/system/files/usenixsecurity25-zohaib.pdf)。

以上为动态上游资料；核对时下载的原件仅用于阅读，不随仓库分发。论文的贡献、
数据与限制以作者原文为准，本笔记的摘要不应替代原文。

### 7.2 协议、标准与项目资料

- AnyTLS 官方仓库：<https://github.com/anytls/anytls-go>
- REALITY：<https://github.com/XTLS/REALITY>；Xray-core：<https://github.com/XTLS/Xray-core>
- TUIC：<https://github.com/EAimTY/tuic>；Hysteria 2：<https://hysteria.network/docs/>
- naiveproxy：<https://github.com/klzgrad/naiveproxy>
- RFC 8446（TLS 1.3）：<https://www.rfc-editor.org/rfc/rfc8446.html>
- RFC 9113（HTTP/2）：<https://www.rfc-editor.org/rfc/rfc9113.html>
- RFC 9000（QUIC）：<https://www.rfc-editor.org/rfc/rfc9000.html>
- RFC 9221（QUIC DATAGRAM）：<https://www.rfc-editor.org/rfc/rfc9221.html>
- RFC 9298（CONNECT-UDP）：<https://www.rfc-editor.org/rfc/rfc9298.html>
- RFC 9484（CONNECT-IP）：<https://www.rfc-editor.org/rfc/rfc9484.html>
- RFC 5869（HKDF，本项目密钥派生所用构造）：<https://www.rfc-editor.org/rfc/rfc5869.html>

外部项目的设计目标与状态以其官方资料为准；本笔记没有复制其代码，也没有用外部
项目名义为 LC-1 的安全性或抗审查能力作担保。
