# 调研笔记：隧道、原生加密与流量形态

本笔记服务于本仓库的 LC-1 参考实现：先说明常见方案各自在解决什么问题，再对照
本实现哪些已经做到、哪些没有做、哪些需要实测。它是工程层面的设计背景，不是
对这些项目的基准评测，也不构成“无法被识别/无法被阻断”的结论。协议资料以文末
列出的官方仓库、项目文档和 RFC 为准；查阅日期为 2026-12-28，项目状态可能变化。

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
  更不能消除时序和方向特征。本实现没有自适应填充、空闲/下载/上传不同策略或
  可协商填充表。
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
讨论弱网、带宽与伪装等目标。它们和“TCP 上 TLS + HTTP/2 + 自定义复用”的取舍
不同：

| 维度 | QUIC 系 | 本实现 |
| --- | --- | --- |
| 承载 | UDP，必须允许相应出站流量 | TCP/HTTPS，通常更容易通过只放行 TCP 的网络 |
| 丢包 | 每流独立重传，减少不同流之间由 TCP 重传造成的直接队头等待 | 所有 LC-1 流共用一条 TCP/HTTP2 连接；外层丢包可能延迟整条会话 |
| UDP 代理 | QUIC 数据报/流可自然承载数据报映射 | SOCKS UDP 被装进可靠有序的加密帧，仍受外层 TCP 丢包影响 |
| 网络现实 | UDP 限速、阻断、NAT 映射/超时、运营商 QoS 都会影响体验 | 同样会被 TCP 阻断、TLS 指纹和行为分析识别 |
| 成熟实现 | 已有独立 QUIC 栈、拥塞控制、0-RTT 等工程积累 | 复用 Go HTTP/2 TCP 的可靠性/拥塞控制，无自己的丢包恢复 |

“UDP 更快”或“TCP 一定被识别”都不是可脱离网络的定律。没有对相同线路、相同
丢包率、相同并发负载做测量，本项目不声称优于或劣于任一 QUIC 实现。与 TUIC
相比，本实现也没有 0-RTT、原生 QUIC 流调度或配额控制。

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

以下是静态推导，不是抓包测量。外层 TLS 1.3、HTTP/2 DATA、TCP 分段还会再增加
头、拆分或合并，实际 `pcap` 必须以后续实测为准。

- 内部握手消息是固定 169 字节 Hello；服务器先回 206 字节（Hello+Finished），
  客户端再回 37 字节 Finished。之后才有业务数据。这个固定长度序列很容易与
  “普通浏览器打开网页”的 ClientHello/证书/HTML 大小分布区分；本实现没有在
  这些阶段填充到通用 TLS 记录大小。
- 完成握手后的每个 LC-1 记录，载荷先补齐到 256 字节倍数，密文再加 16 字节
  GCM 标签与 4 字节长度前缀。因此最小记录是 276 字节。但一个本地 `write(1)`
  不保证对应一个外层 TLS 记录或一个 TCP 包：HTTP/2 写调度、TLS 缓冲、TCP
  Nagle/延迟 ACK、路径 MTU 都会重组。
- 外层 HTTP/2 自身有 SETTINGS、WINDOW_UPDATE、HEADERS 等控制帧；本地 Go
  HTTP/2 库决定它们的数量和时机，本实现无法像浏览器栈那样调整所有细节。
  内层另有一套每流信用，只控制 `DATA` 载荷，不会把内层帧边界暴露成真实的
  HTTP/2 流边界。
- 每个新会话都做一次带证书的外层 TLS、HTTP/2、短期票据、内层 X25519+双方
  Ed25519 握手；票据描述里附带新 nonce，不能把一条会话的密文记录搬到另一条。
  多次请求可能在已有会话内复用，形成突发，也可能触发新会话。没有流量整形时，
  空闲/突发、上下行比例和连接节奏是可见的元数据。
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
| 指纹与流量整形 | Go 原生网络栈、固定外层路径、256 字节分桶 | 未做浏览器拟态/自适应 padding |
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
   填充；在 HTTP/3/DATAGRAM 或 QUIC 上实现另一传输后端，与本实现做同条件比较。
5. **正式验证**：对握手、Finished、重放、记录序号/窗口边界与失败状态机写状态
   模型测试；条件允许时请独立密码学/协议审计，再谈生产部署。

## 6. 参考资料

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
