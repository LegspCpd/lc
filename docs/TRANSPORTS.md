# 外层传输、TLS 指纹与边界（v2.3.0–当前 main）

`v2.3.0` 把“LC-1 会话”和“如何把字节送到对端”分开。内层仍是
[LC-1 v1](PROTOCOL.md)：Ed25519 双向身份、X25519 握手、AES-256-GCM 记录以及
多路 TCP/UDP 都未改变；新增的是外层载体（carrier）和客户端 TLS ClientHello
配置。它们是本仓库自己实现的传输方式，不是对其它代理项目的代码复制或原生
协议兼容层。

## 1. 五种外层载体

前四种 TCP 载体是真实 TLS 1.3，服务端证书与私钥仍由运营者提供的文件决定；
`v2.9.0` 的 `quic` 把 TLS 1.3 直接集成进 UDP 上的 QUIC 握手。载体只控制 TLS
如何承载字节及内部分帧：

| `transport.mode` | TLS 之上 | 鉴权头 | 适用场景 |
| --- | --- | --- | --- |
| `https`（默认） | HTTP/2 `POST`，请求/响应体是 LC 记录字节流 | `https` + `golang` 保持旧版裸 `LC1 …`；其它组合用 `Bearer LC1 …` | 兼容旧配置，标准 HTTPS 反向代理 |
| `grpc` | HTTP/2 `POST`，`application/grpc`，每个消息前有 gRPC 风格 5 字节头 | `Bearer LC1 …` | 只接受 HTTP/2 与 gRPC 内容类型的路径 |
| `ws` | TLS 1.3（ALPN `http/1.1`）→ HTTP Upgrade → RFC 6455 二进制帧 | `Bearer LC1 …` | 只允许 H1 Upgrade 的 WebSocket 路径 |
| `httpupgrade` | TLS 1.3（ALPN `http/1.1`）→ HTTP `Upgrade: httpupgrade` → 原始字节流 | `Bearer LC1 …` | 支持自定义 Upgrade 的 H1 路径，帧开销比 WebSocket 少 |
| `quic` | UDP 上的 QUIC v1，TLS 1.3 + ALPN `lc-quic-v1`，一条双向流；可叠加默认关闭的实验性外层包混淆（lc legacy AEAD 或原生 Salamander 格式），及两端显式开启的实验性 RFC 9221 UDP 关联 | 无 HTTP 头或外层票据；LC-1 内层签名认证 | 能直通 UDP 的网络；不是 HTTP/3，也不能穿过仅 TCP 的反向代理 |

要点：

- **一次只选一个载体。** 服务器按当前模式接受新连接：`quic` 通过 UDP/QUIC
  准入，其余四种按 `mode + path` 经 TCP/TLS 准入；同一路径的其它合法 HTTP
  方法或内容类型走 cover/404。旧连接不因热切换被驱逐，关闭后重新连接就必须
  使用新设置。例外是下面说明的 QUIC 包信封：启用、关闭或换包层密钥会关闭
  旧 QUIC 会话。原生 QUIC 数据报开关不驱逐旧会话，只影响之后建立并完成
  内层认证的 QUIC 会话。`runServer`/`lcd` 始终同时监听 TCP/TLS 与 UDP/QUIC；若当前模式
  不是 `quic`，新的 QUIC 连接在协商后即被拒绝。
- **路径规则的适用范围。** 配置仍共用一份归一化的 `transport.path`：
  `transport.path` 省略时取旧 `stream_path`（服务端）或 `server_url` 的路径
  （客户端），必须以 `/` 开始、最长 1024 字节、不含空白/控制字符/`?`/`#`/`\`。
  TCP 的四种载体按此路径分流；`quic` 不使用 HTTP 路径或查询串作为准入条件，
  但保留同一字段以维持配置、面板与 bundle 的兼容。bundle 的外层 URL 仍是
  `https://主机/path`，仅用来告知主机、UDP 端口与配置；`lc` 客户端不会向这个
  URL 发起 HTTP 请求，而是直接向同主机的 UDP 端口拨 QUIC（URL 无端口时用
  443）。
- **别名。** `h2`、`http2` 归一化为 `https`；`websocket` → `ws`；
  `http-upgrade` → `httpupgrade`；`go` → `golang`。配置保存后端内值，客户端
  `server_url` 也会改成与 `transport.path` 一致。不需要在 URL 后面再拼一次路径。
- **`quic` 的指纹限制。** `quic` 只接受归一化为 `golang` 的指纹；归一化并
  保存后，`quic + chrome/firefox/safari/edge/ios` 会被 `lc` 配置加载和管理
  API 拒绝，而不是悄悄改用其它栈。面板选中 QUIC 时自动选择并禁用其它档位。
- **不是每一层都在模仿现成协议。** `ws` 实现 RFC 6455 所需子集；`https` 是普通
  HTTP/2；`grpc` 只模仿 gRPC 的 5 字节消息框，不实现 protobuf、服务注册、
  gRPC 状态 trailer 或通用 gRPC 调用；`httpupgrade` 只是本项目的自定义
  Upgrade 外形（Edge/Go 的 `http.Hijacker` 路径），没有额外加密或填充。

### `https`

保持旧版 wire format：HTTP/2 强制，单条双向 POST 承载一条 LC 会话，头为
`application/octet-stream`。`transport` 完全省略、`mode=https` 且
`fingerprint=golang` 时仍发送旧式 `Authorization: LC1 …`，使旧中继能理解新
客户端。其它情况发送 `Bearer LC1 …`；v2.3.0 服务器两种拼写都接受。这是为兼容
旧客户端保留的细节，不是两种不同的认证算法。

### `grpc`

客户端仍通过 uTLS 或 `x/net/http2` 建立 HTTP/2；路径使用配置值，`POST` 带
`Content-Type: application/grpc`、`Accept: application/grpc`、`TE: trailers`。
LC 记录字节由 `grpcPayloadStream` 切成消息：1 字节压缩标志必须为 0，随后 4 字节
大端无符号长度，再接原始载荷。发送端每块最多 32 KiB；接收端单消息上限 4 MiB，
更大的消息或压缩标志为 1 都直接断开。这一层不引入 protobuf 或压缩，因此
“gRPC 风格”只描述线形状；不要把路径直接挂到需要完整 gRPC 语义的通用网关。

### `ws`

客户端只提供 `Sec-WebSocket-Version: 13` 和随机的 16 字节 base64 key，服务器
返回 101 并验证 `Sec-WebSocket-Accept`。之后双方只发送 FIN=1 的二进制数据帧；
客户端帧使用每帧随机 4 字节掩码，服务器帧不加掩码。发送端每帧最多 32 KiB，接收
单帧上限 16 MiB。收到 Ping 时用 Pong 原样回应，Pong 被跳过；Close 造成 EOF。
分片（continuation）、文本消息、扩展协商（含 permessage-deflate）和子协议均
不支持，出现就断开。这里不是通用 WebSocket 库，也没有浏览器 JavaScript 运行时。

### `httpupgrade`

客户端在 TLS 1.3 + ALPN `http/1.1` 上发送
`GET <path> HTTP/1.1`、`Connection: Upgrade`、`Upgrade: httpupgrade`、
`Authorization: Bearer LC1 …`。服务器鉴权成功后 hijack 连接并回
`101 Switching Protocols`，之后直接交换 LC-1 握手与记录，无 WebSocket 帧。
Upgrade 名字是本项目的约定，不保证任何 CDN 或通用反向代理认可它；要求上游
保留 `Connection`/`Upgrade` 并允许 HTTP/1.1 长连接，否则会在到达 LC 握手前
失败。

### `quic`

`v2.9.0` 使用 `github.com/quic-go/quic-go v0.59.0` 实现真正基于 UDP 和 QUIC
传输的载体，而不是把 UDP 套在旧 HTTP/2 里。TCP 中继仍监听 `listen`，QUIC
监听同一 `host:port` 的 UDP（`lcd` 的 `RelayListen()`）；两端必须允许该端口
的 UDP，客户端可从临时 UDP 源端口连接。QUIC 使用服务端配置的中继证书完成
TLS 1.3，协商专用 ALPN `lc-quic-v1`，随后一条客户端发起的双向流承载原来的
LC-1 握手、AES-GCM 记录、多路流与 UDP 关联。它不协商 `h3`，不发送或接受
HTTP/3 帧，也不使用 HTTP 路径、Authorization 头、伪造 UA 或外层 Ed25519
票据。`transport.path`、指纹、统一下发的 bundle 结构仍保留，见上文适用范围。

外层验证使用配置的 `server_name`、系统根或 `ca_file`，与客户端配置固定的
服务端内层 Ed25519 公钥是两道不同的检查；服务端仍通过内层签名/允许列表认证
具体客户端。两者都不接受 0-RTT：客户端不启用早数据，服务端检查
`Used0RTT == false`，同时要求 TLS 1.3、握手完成、预期 ALPN 和当前模式为
`quic`。服务端每 QUIC 连接最多接受一条客户端双向流，不允许对端开单向流；
握手/空闲参数分别为 10 秒/120 秒，不启用应用层 keepalive。监听器通告 RFC 9221
DATAGRAM 扩展，但只有下面说明的两端显式 opt-in 才把它用于 UDP 关联。
外层连接在内层会话结束或内层握手失败后关闭，不把未经认证的尝试计入会话数、
在线人数或流量。

**能力边界：** QUIC 流是可靠、有序、带拥塞控制的字节流，不是原始 UDP 数据报
转发。默认的 SOCKS5 UDP ASSOCIATE 即使外层选 `quic`，数据报仍经 LC-1 记录和
QUIC 流传输，多个 LC 流与 UDP 关联共享这一条外层流；丢包重传可能造成队头
阻塞，吞吐受 quic-go 的流控、拥塞窗口与路径影响。`v2.25.0` 可以显式选择原生
QUIC 数据报来避免对 UDP 关联做重传；TCP 流和控制记录仍是可靠有序流。两条路径
都没有 Hysteria2 的原生协议、Bandwidth/Brutal 配置、丢包优先调度、端口跳跃、
原生 Salamander 线兼容或经实测可比的性能，也没有 HTTP/3 站点伪装。中间盒或
CDN 不支持 UDP、UDP 被限速、或只允许 TCP 443 时不能靠此档穿透；它增加了一条
不通向原生 Hysteria/其它 QUIC 代理的 LC-1 路径，不保证提升抗封锁性。

#### 实验性可选的原生 QUIC 数据报（`v2.25.0`）

`transport.lc_quic_datagrams: true` 是默认关闭的 QUIC 专用开关。它把 lc 本地
SOCKS5 UDP ASSOCIATE 的应用数据报放到 RFC 9221 不可靠数据报上，而不是写入
LC-1 的 `FrameUDP` 再经可靠 QUIC 流重传。**服务端和客户端必须同时使用支持该
特性的版本并显式开启**；不自动探测、不静默回退。省略或 `false` 时与原版完全
相同，仍走可靠 LC-1 UDP 流。非 `quic` 模式携带 `true` 被归一化拒绝；面板与
bundle 携带该布尔值。它只覆盖 lc 内置 SOCKS5 UDP 中继，不表示 TUN、`lc fleet`
的其它模式、第三方客户端或 QUIC 外层本身自动获得数据报；Windows/Android TUN
的原生 UDP 转发仍未实现。

- **关联与复用。** 客户端通过已认证的可靠 LC-1 流发送新的控制帧
  `OPEN_NATIVE_UDP`（类型 `12`，客户端发起奇数流 id）；服务端仍以
  `OPENED`/`RESET` 确认或拒绝。每个关联对应服务端一个独立通配 UDP 套接字，
  沿用首个客户端数据报锁定对端、保留数据报边界、无 SOCKS FRAG 的既有规则。
  `FrameUDP` 只允许旧的可靠 UDP 类型，`OPEN_NATIVE_UDP` 的关联不接收
  `FrameUDP`；TCP 的 `OPEN`/`DATA`/`WINDOW_UPDATE` 等控制帧继续在可靠流上。
  会话关闭或关联重置会结束对应中继；UDP 中继自身的尽力而为语义没有变成可靠
  消息队列。
- **数据报格式与保护。** 每份 QUIC 应用数据报为 `magic("LC1D", 4 字节) ||
  association_stream_id(大端 uint64, 8 字节) || payload`，共 12 字节 lc 头；
  `payload` 是该关联既有的内层 SOCKS5 UDP 内容：去程为去掉三字节
  `RSV/FRAG` 后的目标地址、端口与数据，回程为服务端编码的上游来源地址、
  端口与数据。客户端写入本地 SOCKS5 UDP 套接字前再补回三字节头，因此
  12 字节 lc 头之后并不是一张完整的原始 UDP 报文。流 id 必须非零且为奇数。数据报与可靠的 LC-1 记录共享同一条 QUIC
  TLS 1.3 连接，但不在 LC-1 的 AES-GCM 记录内，也不使用每条记录的分桶填充、
  抖动、CHAFF 或计数式防重放。它们有 QUIC 发包保护和 RFC 9221 的丢包语义，
  **没有应用层重传、确认、重排或去重**。缺少完整标识、id 无效的数据报被丢弃；
  未知、已结束或不匹配原生类型的关联 id 被忽略，不创建流。原生模式并非端到端
  不可追踪或不可观测的承诺；本版未评估组合包信封能否改变原生数据报的可观测性，
  不把它作为流量分析抗性措施或性能优化。
- **MTU、拥塞与非保证投递。** 默认 `v2.25.0`/`v2.29.0` 路径不切片或重组应用数据报；`v2.30.0` 另增默认关闭的应用层分片档，见下一小节。未启用该档时，发送前的逻辑载荷
  （地址元数据加应用数据）不得超过 `maxFramePayload`，即 65,536 字节；
  超过该上限的请求在业务分支提前忽略，不进入原生发送。即便未超过 64 KiB
  逻辑上限，线上仍受当前 QUIC 路径允许的数据报大小、QUIC 自身帧/TLS 开销、
  lc 12 字节头与外层包信封约束；可用额度由 quic-go 按连接决定。超过当前
  额度时 `DatagramTooLargeError` 被当作丢弃，不能把该次发送误认为已送达；
  其它原生写错误则按会话/关联的错误路径处理，不是成功计量。小包也可能被
  网络或队列丢弃。接收区分关联后沿用既有的 256 项有界队列，队满时静默丢新包
  而不是卡住整条 LC-1 会话；本版没有新增可观察的逐关联丢包计数。外层包发送
  队列拥塞可能让原生发送等待；这不把 TCP 或其他流变成不可靠。
- **计量与访问策略。** 以下是服务端对其已认证且获准会话的观测口径，不表示
  客户端无界丢包可被精确统计，也不表示 UDP 对端实收。成功交给
  `SendDatagram` 或由 `ReceiveDatagram` 返回的非空原始 lc 数据报字节
  （含 12 字节头及内层地址元数据，不含更外层 QUIC/TLS 开销）计入该会话所属
  `quic` 载体的 `record_rx/tx_bytes`；服务端的原生接收发生在校验、解复用和
  队列入队之前，所以坏帧、队满/路径丢弃仍可能计入外层字节，记录字节也可能
  高于应用载荷字节。回程仅当 `SendDatagram` 成功才按交出的内部载荷计入
  `payload_tx_bytes`；去程仅当解析出的应用数据实际写入上游 UDP 套接字才按
  写入的字节计入 `payload_rx_bytes`。地址元数据与 lc 12 字节头不计入应用载荷。
  服务端持久有效载荷软配额及按载荷计量的聚合限速继续作用于该路径，可中止
  等待配额或超额的会话；配额不是对端实收或可靠重传账本，写入套接字后的
  网络丢包不回滚计数。该口径只涉及 lc 服务端已认证并被准入的会话，不是抓包计费。
- **兼容、切换与失败模式。** 两端同版且 opt-in 后，新会话用
  `EnableDatagrams` 的 QUIC 载体；服务端监听器始终通告能力，但应用层仅在自身
  配置启用且内层认证通过后装配原生数据报通道。关闭本端开关后新客户端默认发送
  旧的 `OPEN_UDP`，继续可靠路径。服务端在会话完成内层认证时读取并固定原生
  准入，开关变化不主动断开已有会话，也不改变其已装配的通道：从关到开只影响
  之后新建并认证的会话，旧会话上的原生请求仍会被拒绝；从开到关之前建立的
  会话可继续使用原生路径。客户端进程内配置不热更新，需重启后用新配置重连。
  客户端已启用而同版服务端未启用时，服务端只对该关联返回 `RESET`，拒绝该
  次请求而不静默改走可靠 UDP，可靠 TCP 会话可继续；旧服务端/客户端不保证能
  协商这个新帧。要退回兼容路径，两端关闭开关并重连/重新下载 bundle；现在不
  提供自动回退、按数据报大小分级或混合传输。原生模式不宣称实测吞吐或延迟提升。

#### 实验性原生 QUIC 数据报分片（`v2.30.0`）

`transport.lc_quic_datagram_fragment_size` 是附加在 `lc_quic_datagrams: true`
之上的整数，默认 `0`；非零须为 `128..1200`，且只允许用于 `quic` 载体。
它只处理已经编码的不可靠 `LC1D` 报文。省略、`0` 或未启用原生数据报时，
线上与旧实现一致，不存在自动分片或按大小回退。**两端都须升级并使用能识别
分片的新配置；本端须非零才接收 `LC1F`，推荐两端采同一阈值，但线格式不协商
阈值。** 一端启用、另一端关闭会令大消息变成对端不认识的 `LC1F` 而丢弃；
小到不超过阈值的消息仍是普通 `LC1D`。本档不适用于可靠 `FrameUDP`、TCP、
普通 QUIC 握手或 QUIC 包信封本身。

- **何时拆分、如何编码。** 编码后的 `LC1D` 为 12 字节头加内层关联载荷，
  总长不得超过 65,548 字节。若其长度超过本端阈值 `F`，发送端把整份
  `LC1D` 字节流顺序切成每块最多 `F-16` 字节；每块前面放 16 字节头：
  `magic("LC1F", 4) || message_id(uint64 大端) || index(uint16 大端) ||
  count(uint16 大端)`。`message_id` 在每条已认证连接内由 1 递增且不为零，
  每条逻辑消息的 `count>=2`，首片索引为 0，末片可短于其它片。按最小阈值
  128 与最大报文，片数最多 586。每片作为独立 QUIC 数据报交给外层，线上
  不超过本端指定阈值；外层包信封若启用，仍独立作用于这些已经是 `LC1F`
  字节的数据报，不会在包层后再次拆分。
- **接收、重组与边界。** 仅启用非零阈值的本端会话创建重组器；它是每个
  `Session` 的原生读循环独占状态，不是跨会话共享缓存。分片可乱序到达，
  索引放入对应槽位，全部不同索引到齐且总长不超过 `maxFramePayload+12`
  后才拼回完整 `LC1D`，再走既有 magic、关联 id、类型和队列校验；重组本身
  不认证、不解密，QUIC TLS 保护每一片。零消息号、片数不在允许范围、索引
  越界、空分片载荷、重复索引或同一消息号改变片数的后续片均不推进重组。
  最多保留 32 条未完成消息，超限时先丢最早创建的一条；该消息首个到达的
  分片建立记录时起算五秒寿命，按本地单调时钟计，不因后续片续期，过期项在每个新分片到来时先
  回收（没有新分片时只在会话释放时一并释放）。缺失、丢失或过期后不再拼出
  消息，没有应用层确认、重传、超时通知或保序。尚未完成的迟到片至多开启一个
  不完整的新记录；`v2.35.0` 的近期完成窗口见下。`SOCKS5 FRAG` 独立于此，
  仍然不支持。
- **可选冗余副本与近期去重（`v2.35.0`）。** 发送端字段
  `transport.lc_quic_datagram_fragment_redundancy` 省略或为 `0` 时每片只发
  一份，保持旧线上行为；非零只允许 `1` 或 `2`，且必须同时为 `quic` 载体、
  `lc_quic_datagrams: true` 与非零合法分片阈值。它表示**每片额外**发送几份，
  即总共连续发送 1、2 或 3 份完全相同的 `LC1F` 数据报，消息号、索引、片数、
  阈值及帧头均不变。未超过阈值而未分片的 `LC1D` 仍只发一份；可靠 UDP、TCP、
  QUIC 握手和其它载体不受影响。该字段只控制本端发送；接收端无需设成相同值，
  但必须已启用分片才能理解 `LC1F`，且只有 `v2.35.0` 及以上的接收端具备下述
  近期去重。每片副本紧邻发送，适合容忍部分孤立丢包，不是交织、FEC、按需
  重传或拥塞控制；突发可能同时丢掉整组副本，任一分片的所有副本都未到仍会
  丢弃整条消息。额外副本最多把已分片消息的 `LC1F` 发送量增至三倍（外层包
  信封另计），可能加重路径额度、拥塞、CPU 与计量负担，不承诺更快或更易到达。
  接收端在未完成表之外另保留最多 256 个最近完成的消息号，完成时刻起五秒内
  忽略同号的任意后续片；同号未完成表内已有槽位时仍忽略重复索引。每来一个新
  分片，先按同一本地单调时钟回收超过五秒的未完成项和已完成项；完成缓存超限
  时淘汰最早完成项。因此副本跨过消息完成边界乱序到达时，不会再次交付整条
  消息，也不会在最后一个重复片处新建残留记录。该窗口是资源有界的近期去重，
  不是永久已见集合或恰好一次：五秒后或缓存淘汰后若同号完整分片组再次到达，
  接收端可重新拼出并交付。没有新的确认、重传、保序、超时通知或跨会话状态，
  不据此推断抗丢包性能、抗探测或 Gecko 互操作。
- **失败与资源影响。** 每片仍是不可靠 QUIC 数据报，拆分增加需同时成功到达
  的包数，丢失任一片即丢弃整条业务消息并占用部分重组状态直至回收。QUIC
  路径允许的数据报大小仍取决于连接；若 `SendDatagram` 报告
  `DatagramTooLargeError`（例如阈值超过当前路径额度），发送端按整条消息
  丢弃处理：已排队的前片无法撤回，接收端不会拼出完整消息，余片不再排队；
  启用冗余时，逐片先发完本片的所有副本，再处理下一片；任一发送调用失败时
  与单片路径相同地停止，已排队的其它副本不能撤回，报告成功也不代表整条
  消息能重组。报告“成功排队”不代表任何片或整条消息被
  对端收到。未新增拥塞控制、可靠确认、流控或 Gecko 式跨消息调度；不能由
  本档推断更快、更抗丢包或更隐蔽。重组器状态只归已认证的原生通道，未认证
  的 QUIC 流不会创建它。
- **计量口径。** 每片成功交给外层发送端点时按整片线上字节计入该 `quic`
  载体的记录发送量；`v2.35.0` 的每份额外副本各计一次，因此冗余字节计入
  记录发送量和由其扣减出的开销，不计入业务有效载荷。服务端在原生端点收到
  外层分片即计入记录接收量，随后才重组，因此坏片、重复片、被去重窗口丢弃的
  副本及残缺消息也计入外层记录字节。业务有效载荷仍
  只按既有口径计入：去程写入上游 UDP 套接字、回程成功交给原生发送端点的
  内部载荷；16 字节分片头和丢弃的片不计入业务载荷，也不重复累计内层
  `LC1D`。服务端软配额及限速仍按有效载荷计量，不把这些外层字节当作对端
  实收或写进可靠账本。
- **面板、配置与切换。** “外层传输与 TLS 指纹”卡的 QUIC 原生数据报复选
  框下新增数值输入 `原生数据报分片线上限（字节）`：未勾选原生数据报时
  禁用并清零；勾选后 `0` 表示关闭分片，否则只接受整数 `128..1200`。
  面板把该值与原生开关一并交给受保护的 `PUT /api/transport`、持久化到
  `panel.json`/同步的 `server.json`，并随客户端 bundle 的 `transport`
  下发。直接用 `server.json`/`client.json` 配置时须确认客户端 bundle
  确实取得新字段；切换成非 QUIC 或关闭原生数据报会将被忽略的阈值清零，
  单独改阈值不会把既有可靠 UDP 会话改为原生通道。与原生开关相同，服务端
  在新会话完成内层认证时固定该值，已有会话继续原来的分片、原生或可靠
  路径；修改需新建连接/客户端重连及重新下载 bundle。`v2.35.0` 在分片阈值
  输入下增加“每个 LC1F 分片的发送份数”下拉框，显示 1–3 份，对应提交字段
  的额外副本数 `0..2`。未勾选原生数据报、阈值不是正数或切换非 QUIC 载体时
  禁用/清零冗余；阈值改为 `0` 也会清除额外份数，重新填合法阈值不会自动恢复
  旧选择。非法额外副本数或未启用分片却在直接配置中设置非零冗余会被归一化
  拒绝。面板随受保护的传输更新保存该字段并下发到 bundle；已有会话保持建立
  时固定的发送份数。回退到未分片路径时
  把阈值设为 `0`，回退旧二进制还需关闭原生数据报。

#### 实验性可选的 QUIC 包信封（`v2.13.0`）

默认关闭；省略两个字段或 `lc_quic_packet_obfuscation: "none"` 时，线上仍是普通
QUIC 数据报。`lc_quic_packet_password` 是首尾去空白后的 UTF-8 共享秘密。
`v2.13.0` 的 `"salamander"` 档是 **lc 自有的 legacy AEAD 包信封**，名称只是
历史命名；`v2.29.0` 另增 `"salamander-native"` 档，采用上游 Salamander 的
盐值 XOR 数据报格式。两档都只包裹 `quic` 模式的 UDP 外层，不把 LC-1 变成
Hysteria2：没有其客户端/服务端协议、认证流程、ALPN 或拥塞控制。以下分别列出
两档契约，默认档及 legacy 档的既有行为保持不变。

**legacy `salamander`：lc 自有 AEAD 档。**

- **密钥与 AEAD。** 两端用 `BLAKE2b-256("lc experimental quic packet salamander v1\x00" || password)` 派生 256 位密钥，采用 IETF ChaCha20-Poly1305；不是 XChaCha。每个数据报从系统 CSPRNG 取独立 96 位随机 nonce，密钥是静态预共享秘密。密码须为 16–128 个 UTF-8 字节。它不是客户端身份，不是前向保密协商，也不替代 TLS 1.3 证书校验或 LC-1 的 Ed25519 认证；持有包密钥只可生成/解开伪装层，不能因此通过 QUIC 或 LC-1。
- **线上布局。** 加密并认证 quic-go 交给 UDP 套接字的**整份 QUIC 报文**。线上为 `nonce(12) || ciphertext || tag(16)`；解密所得明文为 `padding_len(1) || quic_payload || random_padding(padding_len)`，`padding_len` 为 0..3 的均匀随机值，填充来自同一 CSPRNG。总开销 29..32 字节，密文长度隐藏内层 QUIC 包号、首字节等可识别格式，但长度变化很小。CSPRNG 失败时加密报错，不降级为明文；长度不足、认证标签错误、长度字段越界、旧密钥或明文探测均在 wrapper 内消费并丢弃，不交给 quic-go。包信封本身没有单独的防重放窗口；QUIC 与 LC-1 的原有重放防护保持不变，不能把此功能宣传成抗主动探测或抗流量分类保证。
- **MTU 预算。** 包装后的 `net.PacketConn` 只暴露普通读写接口，quic-go 不把它当作可启用 DF/ECN/GSO 的 `*net.UDPConn`，路径 MTU 探测不会启动，内层数据报保持 1200 字节初始尺寸。legacy 最坏 1200+32=1232 字节 UDP 负载加 IPv6 的 48 字节头仍为 1280，适配 IPv6 最小 MTU，也小于 IPv4 常见以太网 MTU。代价是没有 PMTUD、ECN、GSO、批量收发等套接字优化；这不宣称吞吐提升。更大的记录层随机填充仍由内层整形控制，不要与外层 0..3 字节混淆。
- **热切换与持久化。** 以下规则适用于两档。新配置先校验并构造新密钥材料，再原子替换中继监听器（客户端在新配置启动时创建自己的包装器）的当前包层配置；每个数据报只在一份已加载的配置下处理。包信封从关到开、从开到关、更换 PSK，或 legacy 与 native 之间切换时，中继主动关闭已登记的旧 QUIC 会话，旧密钥数据报不能继续会话（legacy 在包层丢弃，native 由 QUIC 认证拒绝）；需要重新下载 bundle 并用新配置重启客户端。重复应用同一有效配置（例如只改内层整形）不会因包层而断线；内层整形仍按既有语义仅作用于新会话。仅修改已经是 TCP 模式的路径、指纹或整形不会更换 QUIC 包密钥；选择非 QUIC 模式会关闭包信封并清空密码。`lc_quic_packet_password` 随 `panel.json`、受保护的 `GET /api/overview`、同步的 `server.json` 和客户端 bundle 下发，不是只在浏览器本地保存的字段；管理员应像保护节点其他密钥一样保护面板会话、配置备份与 bundle。
- **校验。** 非空/非 `none` 的未知信封、非 `quic` 模式携带任一信封字段、`none` 带密码均被服务端/客户端归一化拒绝。legacy 密码短于 16 或超过 128 字节被拒绝；面板先按 UTF-8 字节数校验，随后仍由服务端校验。关闭时把选择改回 `none` 并应用，或选择其它载体并应用，即可回到普通线上格式。

legacy 示例仅展示两端共同的外层字段；生产密钥应使用密码管理器生成，不要复用示例：

```json
"transport": {
  "mode": "quic", "path": "/lc/v1/quic", "fingerprint": "golang",
  "lc_quic_packet_obfuscation": "salamander",
  "lc_quic_packet_password": "replace-with-a-random-shared-secret"
}
```

**原生 `salamander-native`：上游同格式盐值 XOR 档（`v2.29.0`）。**

- **来源与线上布局。** 对照的上游是 [apernet/hysteria 的 `extras/obfs/salamander.go`](https://github.com/apernet/hysteria/blob/8dcf134363dfbb333ad7c312a745d463aa8f5218/extras/obfs/salamander.go)（核对的 master 提交 `8dcf134363dfbb333ad7c312a745d463aa8f5218`，2026-12-29）。对 quic-go 给出的每个非空 QUIC 数据报 `P`，lc 从系统 CSPRNG `crypto/rand` 读取 8 字节盐 `S`；计算 `K = BLAKE2b-256(PSK || S)`（256 位摘要），线上为 `S(8) || masked`，其中 `masked[i] = P[i] XOR K[i mod 32]`。固定开销恰为 8 字节；最多承载 `65507-8=65499` 字节的 QUIC 报文，更长或空负载在发送时返回错误。上游源码在该提交使用 `math/rand` 生成盐，lc 使用系统 CSPRNG；这不改变线上字节布局，也不是对上游随机数质量的评价。
- **没有认证或填充。** 该构造比 lc legacy AEAD 档更弱且是有意为之：没有标签、随机填充、独立防重放窗口或对盐的认证。接收时仅检查长度大于 8，随后总是用解出的字节交给 quic-go；错误 PSK、损坏密文或旧密钥不会被这一层判为非法，而会由 QUIC 的 TLS 认证/完整性保护拒绝。盐就写在线上，知道 PSK 的任何人都可生成或解开该层；它不增加身份、前向保密或抗主动探测保证，也不能用来替代 TLS 1.3 或 LC-1。不要把“原生同格式”理解为完整 Hysteria2 的 UDP 加速、拥塞调优或抗分类实证。
- **校验、兼容与测试范围。** PSK 首尾去空白后是 4–1024 个 UTF-8 字节；4 字节下限与上游一致，1024 字节上限是 lc 的配置约束，不是上游线格式限制。该档与原 `salamander`、`none` 互不改写；旧版本和旧配置默认行为不变。实现有固定盐/PSK/负载的独立金标准向量、长度上限、随机源失败不降级、错误密钥/损坏数据仍传给 QUIC 的语义测试、legacy/native 热切换，以及真实 QUIC/TLS/LC-1 回环集成测试。它们证明所选包格式、状态与失败边界；没有执行 Hysteria2 上游二进制或独立原生对端的端到端互通实验，故只声明数据报构造同格式，不声明可直接接入 Hysteria2 服务。

## 2. TLS 指纹档

客户端 `transport.fingerprint` 可选择：

| 值 | 实现 | 附带的 UA（仅对应档） |
| --- | --- | --- |
| `golang`（默认） | Go `crypto/tls` | `lc/1` |
| `chrome` | uTLS `HelloChrome_Auto`（v1.8.2 指向 Chrome 133） | Chrome 133 桌面 UA |
| `firefox` | `HelloFirefox_Auto`（Firefox 120） | Firefox 120 Windows UA |
| `safari` | `HelloSafari_Auto`（Safari 16.0） | Safari 16 macOS UA |
| `edge` | `HelloEdge_Auto`（uTLS 映射到 Edge 85） | Edge 85 Windows UA |
| `ios` | `HelloIOS_Auto`（iOS 14） | Mobile Safari 14 UA |

uTLS 档每次连接都会从预设复制并调整 ClientHello；ALPN 被改成当前载体所必需的
`h2`（`https`/`grpc`）或 `http/1.1`（`ws`/`httpupgrade`）。握手后仍要求
TLS 1.3、协商到预期 ALPN，并执行原来的证书验证与 LC-1 身份校验。档位只是
ClientHello/UA 外形，不是运行 Chrome、Firefox 或真实移动系统：TCP/TLS 时序、
HTTP/2 窗口与优先级、证书链选择、cookie、DOM、TLS 版本回退等并不整套模拟。

**没有 `android` 档。** uTLS v1.8.2 的 `HelloAndroid_11_OkHttp` 只提供 TLS 1.2
ClientHello，没有 TLS 1.3 所需的 supported_versions/keyshare 组合，而本项目不
会把服务器降到 TLS 1.2。Android 客户端可以正常安装并选上表的任一档；其二进制
架构支持与“伪装成 Android 浏览器”是两回事。后续若 uTLS 提供 TLS 1.3 的现代
Android 预设，再增加才有意义。

服务端保存 `transport.fingerprint` 只是为了与客户端 bundle 保持一致并显示；
TLS 指纹由客户端实际发送，服务端不能强制客户端使用某个 uTLS 档。管理员在面板
选择后，旧 bundle 不会神奇改变；下载新 bundle 或手工给客户端更新配置才会生效。

## 3. 配置与切换

`lc init` 新生成的 `server.json`、`client.json` 显式包含：

```json
"transport": { "mode": "https", "path": "/lc/v1/stream", "fingerprint": "golang" }
```

旧配置没有 `transport` 仍可读取，归一化为 HTTPS/HTTP2 + 标准 Go TLS。手工配置
示例（两端 `mode`、`path` 必须相同；指纹可独立选择）：

```json
// server.json 片段
"transport": { "mode": "ws", "path": "/media/stream", "fingerprint": "chrome" }

// client.json 片段
"transport": { "mode": "ws", "path": "/media/stream", "fingerprint": "chrome" }
```

`server_url` 的主机、端口、`server_name`、CA、公钥与私钥文件仍须正确；只改
`transport`。如果 `server_url` 原先带路径，新路径以 `transport.path` 为准。

使用 `lcd` 时推荐在登录后的“外层传输与 TLS 指纹”卡片操作：

1. 选择 `HTTPS · H2`、`gRPC · H2`、`WSS · WS`、`HTTP Upgrade` 或
   `QUIC · UDP`，选 TLS 档与入口路径；QUIC 只允许 `golang` 档。点“应用传输设置”。
   QUIC 模式下还会出现“QUIC 包信封 · 实验性”控件：默认 `None`，可改选
   `Salamander 风格 AEAD`（lc legacy，16–128 字节密码）或
   `Salamander native (salt XOR)`（上游同格式，4–1024 字节 PSK）。短于下限
   或超过上限的凭据由浏览器先按 UTF-8 字节数拦截，服务端仍独立校验；应用后
   输入框仍为密码类型，刷新页面可确认档位与密钥均已持久化。切换档位或更换
   密钥沿用上面的断旧会话规则；原生档不是额外身份认证，也不是完整 Hysteria2
   节点互操作。
   同一字段集还提供默认未勾选的“SOCKS5 UDP 使用原生 QUIC 数据报 · 实验性”
   复选框。勾选并应用后，`lc_quic_datagrams: true` 随面板、同步的中继配置与
   bundle 下发；选择非 QUIC 模式会清除此项。它不需要包信封或密码，也不会
   因为更换包信封而改变已建连接的选择；需要客户端更新并重新连接后才使用
   新数据面。
2. 成功后设置写入 `panel.json`，同步到 `server.json`，并立即作用于中继的新连接。
   更改 QUIC 包信封或密钥会断开旧 QUIC 会话，应重新下载 bundle 并重启客户端；
   只改 TCP 模式不会受此影响。
   概览下方五行 `accepted` 是该进程生命周期内各载体**通过 LC-1 内层认证**的
   会话数，`active` 是当前仍存活的已认证会话数；重启后归零。这个口径对旧载体
   也生效：仅仅到达外层监听、打开 HTTP/QUIC 流或内层握手失败不计入。
3. 在客户端页重新下载 bundle；它包含新的 `server_url`、`transport.mode`、
   `path` 与客户端指纹。重启旧 `lc client`，确认状态后按业务需要让旧会话自然
   结束或主动断开。只改服务器而继续用旧 bundle 时，路径或模式不匹配会表现为
   连接失败。

面板更新 API 为管理员 `PUT /api/transport`，body：
`{"transport":{"mode":"grpc","path":"/media/stream","fingerprint":"firefox"}}`。
它受与其它管理操作相同的会话、同源和 CSRF 保护；传输设置本身是热更新，无需
重启 `lcd`，重启后仍持久化。该卡片不管理 TLS 证书、域名、代理/CDN 规则。

`v2.4.0` 在同一 `transport` 对象中增加两个可选整数：`padding_blocks`（0..64，
默认 0）和 `idle_cover_ms`（0 或 100..60000，默认 0）。例如：
`{"transport":{"mode":"ws","path":"/media/stream","fingerprint":"chrome","padding_blocks":8,"idle_cover_ms":5000}}`。
省略字段按 0；负数、越界值、非整数或未知字段被拒绝。管理员卡片与 `PUT
/api/transport` 一起原子校验、保存并应用到新会话；失败的请求不改变当前设置。
`GET /api/overview` 与下载的 `client.json` 包含这两个字段，重启后恢复。

- `padding_blocks > 0` 时，每条新写出的 LC 记录在原本的 256 字节分桶之外，均匀
  随机追加 0..`padding_blocks` 个额外桶；接近最大记录尺寸时按可用空间截断，
  所以不会超出 LC-1 原密文上限。随机数来自系统 CSPRNG，每记录独立抽取。旧端
  能读取合法加长记录；值为 0 时线上长度与 `v2.3.0` 相同。该选项只改变记录大小
  分布，不解绑外层 HTTP/2、WS 或 TCP 分段，也不掩盖活跃突发。
- `idle_cover_ms` 是每个端点对自身发送方向的静默掩护：发送连接连续无真实记录
  写入时，在 `[t, 2t)` 随机时刻发送一条带认证的 `CHAFF`（16..256 随机字节），
  真实写成功会推迟它。两端都要开启才有双向 cover；这需要两端均为 `v2.4.0+`，
  打开前应同步升级。CHAFF 不改变代理流或信用，不计入业务流量，会消耗真实带宽。
  它不是恒定速率、浏览器访问模式或抗流量分类的保证。

填充与 cover 在记录层生效，因此对五种载体都可用；两条设置独立，可只开一种或都关。
切换后现有会话保留旧设置直到关闭，新会话使用新设置，客户端需重新下载 bundle
并重启。它们不改变外层 ALPN、HTTP 形态、证书或 uTLS 指纹，也不替代 REALITY
等协议级设计。`v2.13.0` 另有默认关闭的 lc 自有 QUIC AEAD 包信封；`v2.29.0`
在同一外层选择中增加上游 Salamander 同格式的盐值 XOR 档，见上节。两者都是
外层的独立可选包混淆，不是记录层整形的替代；后者也不构成完整 Hysteria2 协议。

### 3.1 当前 `main`：浏览器启发式档与兼容

新 `lc init` 的两端模板显式写入 `"lc_traffic_profile":"browser"`。归一化默认：
`padding_blocks=12`、`idle_cover_ms=1800`、`lc_jitter_ms=4`、`lc_chaff_burst=3`、
`lc_opening_padding=3`。显式数值范围分别为 0..64、100..60000（或旧档 0）、
0..500、0..16、0..8；`browser` 中显式 0 仍取该档默认值，没有单字段禁用语义。
`legacy` 是空档位的兼容别名；它保留原来的 `padding_blocks`/`idle_cover_ms`
解释并拒绝新抖动/突发/开头字段。新模板带认证开头填充和突发空闲 `CHAFF`，只有
识别第 9 型帧的端能接收；当前不自动探测对端能力，需两端同步配置。旧配置文件
不修改；旧客户端连接新端也不保证收到正确的对称档位。

`browser` 是静态参数组合，不是从真实站点的浏览器 trace 训练出的生成模型：
它不增加固定握手尺寸、自适应活跃流突发、上下行解耦或伪造 HTTP 头。会增加
CPU/带宽/尾延迟，具体耗损取决于应用记录大小和静默间隔，尚未端到端基准测试。
为兼容部署可把两端都设回 `legacy` 并保留原来的显式字段。详见
[PROTOCOL.md](PROTOCOL.md) 的 `browser` 节与 [LC_VNEXT.md](LC_VNEXT.md)。

## 4. 可以期待什么，不能期待什么

- **有实际变化的观察面。** 默认 HTTPS 是 h2 内容流；`ws` 有标准 HTTP/1.1
  WebSocket 握手和掩码二进制帧；`httpupgrade` 只有一次 H1 Upgrade；
  `grpc` 有消息边界；非 Go 档的 ClientHello 扩展顺序、密码套件与 key share
  形状也不同。`quic` 使用 UDP 上的 QUIC 握手、包号与 TLS 1.3 记录；内层 LC
  记录仍独立加密。
- **不是“套一层就隐身”。** 服务端仍是持有证书的 TLS 终点；新指纹不会隐藏 SNI/IP，
  不创建域前置或借用真实网站的证书链，也不让主动探测自动看起来完全像该浏览器。
  `v2.4.0` 的随机记录加长和静默期 CHAFF 只是可选粗粒度掩护，不改变握手时序，
  也不把活跃流量伪装成浏览器。`https` 和 `grpc` 都要求 h2；`ws` 的 H1 ALPN 与桌面浏览器
  常见同时提供 h2/h1 的行为也有差异。uTLS 预设版本会随浏览器演化过时。
- **没有移植整套原生协议。** 本项目没有 VLESS/VMess/Trojan/Shadowsocks、REALITY
  的临时认证/目标借用、Hysteria2 的原生协议与 UDP/QUIC 调优，也没有多级混淆
  或 CDN 自动部署。`v2.29.0` 的原生档只在可选 QUIC 外层复现上游 Salamander
  的盐值 XOR 数据报构造，便于研究这一包格式；它不提供 Hysteria2 的 ALPN、
  认证、会话或调度，且未做上游对端的端到端互通验证。LC 的 QUIC 载体、额外
  填充、CHAFF 与 legacy AEAD 包信封并非 Hysteria2 的移植或等价替代。不能假装这些节点的原生客户端可以
  直连。QUIC 默认只提供通用 Go 库的可靠流语义；显式 opt-in 的原生数据报只让
  本条 SOCKS5 UDP 关联不做重传，TCP 仍会重传，它也不是 Hysteria 式 UDP 调优。
  参考项目仅
  用于研究其工程取舍，LC 的认证与所有权仍在自己的内层协议。
- **抗封锁有效性未证明。** 代码级测试只能证明所选模式能互通、拒绝错误帧和保持
  原有认证逻辑；没有第三方测量、真实网络对抗评估或性能基准来证明更高的穿透率、
  隐蔽性或速度。合规与风险评估应由部署者根据所在网络自行完成。

## 5. 验证与排错

远端 CI 在 Ubuntu amd64 上构建并原生执行载体矩阵：四种 TCP 载体 × 六种指纹的
24 个组合，加上 QUIC × Go 共 25 个组合。每个组合完成 SOCKS5 CONNECT、写
144 KiB 以上数据、半关闭并逐字节核对 TCP 回显；覆盖 HTTP/2、uTLS、真正的 WS
掩码/帧、H1 Upgrade 与 QUIC 流/UDP 套接字，不是只测归一化函数。另有 QUIC
专项回环测试：经 QUIC 载体的 SOCKS5 UDP ASSOCIATE 回显大小数据报、核对认证
会话计数；未带合法 LC-1 内层握手的 QUIC 流必须被及时关闭，且不能增加计数。
`v2.25.0` 另有原生 QUIC 数据报单测（帧头/错误 magic/id、默认值与载体限制）
和真实 QUIC 回环：opt-in 后经原生 RFC 9221 关联回显两份不同大小的 UDP 数据，
核对实际通道类型、载荷往返以及该载体的 record/payload 收发计量。默认可靠
UDP 路径仍由原集成测试单独覆盖。`v2.30.0` 新增分片阈值归一化与拒绝矩阵、
独立分片/乱序重组/重复与过期/回收边界测试，以及真实 QUIC 回环中将小包与约
6 KiB UDP 业务报文经 512 字节 `LC1F` 线上限送回 SOCKS5 的端到端检查；浏览器
验收覆盖非法阈值提示、启用、保存与刷新持久化。`v2.35.0` 另测额外副本配置
范围与依赖、每片相邻副本的线上顺序、每片丢失首份时仍能由次份重组、未分片
消息不受影响、完成后乱序第二波的重复抑制、近期窗口过期及 256 条容量淘汰
后的有界重新接收，以及真实 QUIC 回环中
带额外副本的分片 UDP 回显和会话配置固定；浏览器验收还检查默认禁用、阈值
关闭时清除冗余、非法阈值先拒绝、保存后刷新恢复两份冗余以及切回 gRPC 清理。
单测用确定性丢首份与合成重复波次验证逻辑，不宣称真实网络丢包率或性能；
该回环只证明 lc 两端在受限
环回额度下的实现，不是跨公网 MTU 探测、丢包基准或与 Gecko 的互操作。
独立单测覆盖 gRPC 分帧/压缩拒绝/超大消息、WS
掩码/fragmentation 拒绝与 ping/pong、路径/别名拒绝和关闭后响应投递竞态；面板
新增整形检查覆盖随机填充的尺寸包络与旧读取端兼容、静默 CHAFF、非法帧拒绝、
五种载体的端到端启用/整形测试，以及面板字段校验、持久化与 bundle/重启恢复。
其它 Linux/Android
架构仍只是交叉编译与发布验证，详见 README。

排错先看 `lcd` 日志或客户端错误：TLS 版本/ALPN 不匹配通常是中间代理终止了
HTTP/2 或强制 HTTP/1.1；H1 Upgrade 需要代理显式保留升级头；`grpc` 可能被通用
gRPC 网关当作不完整服务；QUIC 先检查双方防火墙/NAT 的 UDP 端口、证书名和是否
误把 `lc-quic-v1` 当作 HTTP/3；TCP 代理/CDN 不能转发 QUIC 档。`golang` 档是最
保守的互操作基准，QUIC 也只支持该档。用 `golang` 档先验证其余模式与路径，
再切浏览器档，可区分载体问题与指纹握手问题。
