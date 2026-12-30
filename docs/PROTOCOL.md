# LC-1 线协议（实现版本 1）

本文描述本仓库 `lcVersion=1`、`lcSuite=1` 的实际内层线上格式，以及默认
HTTPS/HTTP2 载体的外观。`v2.3.0` 的其它载体只改变 TLS 之上的分帧/请求形状，
`v2.9.0` 的 QUIC 载体把 TLS 1.3 与 LC-1 可靠流放进 UDP 上的 QUIC，均不改变
本文定义的 LC 握手、记录与流帧；五种载体见第 6 节和
[TRANSPORTS.md](TRANSPORTS.md)。多字节整数均为大端。这是一个便于审计与实验的
参考规范，不是 IETF 标准。

## 1. 角色与分层

```text
本地应用 ──SOCKS5(TCP/UDP)── lc client
                                  │
                 默认：HTTPS / TLS 1.3 / HTTP/2
                 POST /lc/v1/stream  (单条双向流)
                                  │
                               lc server ──TCP/UDP── 目标
```

- 外网传输：默认是 Go `crypto/tls` + `net/http`；TLS 最低 1.3，客户端只接受
  HTTP/2。可选载体为 HTTP/2 上的 HTTPS 或 gRPC 风格分帧，以及 H1 上的
  WebSocket 或 `httpupgrade`；uTLS 档仅改变 ClientHello，不改变下列记录。
- 外网认证：定时 Ed25519 票据在 HTTP `Authorization` 头中，经 TLS 保护。
- 内层握手：在外层载体提供的双向字节流上交换固定长度握手消息；X25519 临时密钥
  协商共享秘密，双方 Ed25519 身份签名、HMAC 密钥确认。
- 内层记录：两个方向各自 AES-256-GCM 加密；记录载荷是带流控制的 LC-1 帧。
- 每条外层连接只承载一条 LC-1 会话；客户端按需建立、会话死亡后重建。下面
  第 2 至第 5 节是默认 HTTPS/HTTP2 的外观与共同内层格式，不表示只有这一种载体。

## 2. 默认 HTTPS 外观与票据

客户端请求：

```http
POST /lc/v1/stream HTTP/2
Authorization: LC1 <id>.<issued>.<nonce>.<signature>
Content-Type: application/octet-stream
Accept: application/octet-stream
User-Agent: lc/1
```

- `id`：客户端 Ed25519 公钥的 SHA-256 摘要前 16 字节，小写十六进制（32 字符）。
- `issued`：无符号十进制 Unix 秒，实际上按 `int64` 解析。
- `nonce`：16 随机字节，无填充 base64url。
- `signature`：64 字节 Ed25519 签名，无填充 base64url。
- 被签名消息：`"LC1 outer ticket\x00" || SHA256(server_name) || u64be(issued) || nonce`。
- 服务器按 `(client_id, nonce)` 在进程内缓存已接受票据；有效时钟偏差为 ±90 秒。
  票据每次都重新生成，不复用。服务器先验允许列表、时间、签名，再消费 nonce。

只有方法为 POST、路径为 `/lc/v1/stream` 且票据有效才进入会话。其余请求交给
cover handler；默认只返回占位首页/404，`cover_upstream` 可配置反向代理。反代前
会移除以 `LC1 ` 开头的 Authorization 头。有效票据的会话立即返回 `200 OK` 并
Flush，随后在正文中做内层握手；因此“收到 HTTP 200”不等于内层认证成功。

票据是短期持有者证明，不是会话密钥。内层身份仍由固定公钥和签名验证。

## 3. 内层握手

握手消息固定 169 字节，ClientHello 与 ServerHello 共用布局：

| 偏移 | 长度 | 字段 |
| ---: | ---: | --- |
| 0 | 4 | magic：两个方向都是 ASCII `LC1H` |
| 4 | 1 | kind：ClientHello=1，ServerHello=2 |
| 5 | 2 | 版本=1 |
| 7 | 2 | 密码套件=1 |
| 9 | 32 | 发起方随机 nonce |
| 41 | 32 | 发起方临时 X25519 公钥 |
| 73 | 32 | 发起方长期 Ed25519 公钥 |
| 105 | 64 | 对前 105 字节相关上下文的签名 |

ClientHello 前 105 字节记作 `CH`：

1. 客户端先发送 `CH || client_signature`。
2. 服务器检查版本/套件，要求长期客户端公钥在允许列表中，然后验证
   `Ed25519.Verify(client_pub, "LC1 client signature\x00" || nameHash || CH, sig)`。
3. 服务器生成临时 X25519 密钥与随机 nonce，构造 ServerHello 前 105 字节 `SH`。
4. 服务器签名消息为
   `"LC1 server signature\x00" || nameHash || CH || SH`，包括完整带签名的
   ClientHello，因此客户端签名也被服务器签名覆盖。
5. 客户端验证服务器长期公钥等于固定值、ServerHello 签名有效，然后双方用
   X25519 临时私钥与对方临时公钥计算 32 字节共享秘密。

其中 `nameHash = SHA256("LC1 server name\x00" || server_name)`；服务器名使用配置
原始字符串，不做大小写或尾点规范化，所以两端必须逐字一致。

### 3.1 密钥派生

- `transcriptHash = SHA256(ClientHello || ServerHello)`，这里每条 Hello 都包含签名，
  共 338 字节。
- `salt = SHA256(transcriptHash || nameHash)`。
- `PRK = HMAC-SHA256(salt, X25519_shared_secret)`（HKDF-Extract）。
- HKDF-Expand 使用 RFC 5869 的 `T(i)=HMAC(PRK,T(i-1)||info||i)`，SHA-256：
  - 客户端→服务器 AES-256-GCM key：info=`"LC1 c2s aes-256-gcm key"`；
  - 服务器→客户端 AES-256-GCM key：info=`"LC1 s2c aes-256-gcm key"`；
  - 客户端确认 key：info=`"LC1 client finished"`；
  - 服务器确认 key：info=`"LC1 server finished"`。
- 确认标签：客户端 `HMAC(client_finished_key, transcriptHash)`；服务器同理。

握手最后一步的 Finished 为 37 字节：ASCII `LC1F`、1 字节角色标记、32 字节 HMAC。
服务器角色标记为 4，客户端为 3。服务器发送 `ServerHello || server Finished`；
客户端先验证服务器 Finished，再发送自己的 Finished；服务器验证后双方进入记录层。

### 3.2 安全属性与注意点

- 两把长期 Ed25519 身份密钥只用于签名；临时 X25519 提供前向保密；每条会话和
  方向使用独立流量密钥；Finished 确认双方确实派生出相同密钥。
- 客户端依赖外网 TLS 证书校验（系统根或 `ca_file`）并额外固定内层服务器公钥；
  服务器同时检查票据与内层客户端签名。重放票据由短期时间窗与内存 nonce 表限制。
- 服务器名 hash 同时进入签名与派生盐。当前没有协议降级或密文套件协商：版本或
  套件不是 1 即拒绝。
- 这是自定义组合协议，没有正式密码学安全性证明；不能把“使用标准原语”理解为
  “已经过审计”。

## 4. 记录层

完成握手后，每个方向是有序记录序列。每条记录格式：

```text
u32be sealed_len | AES-256-GCM ciphertext_and_16_byte_tag
```

加密前的明文是一个或多个 256 字节桶中的**单帧**：

```text
u8 type | u8 flags | u16 reserved(=0) | u64be stream_id | u32be payload_len | payload | zero padding
```

- 每帧明文长度是 256 的正整数倍；`payload_len <= 65536`。
- `type` 为 1..11；`reserved` 必须为 0；当前 `flags` 发送方写 0，旧数据帧
  接收方不据其改变语义，`CHAFF`、`PING`、`PONG` 则按下文严格校验零值。
  载荷后的填充全为 0，接收时检查；载荷中
  任意字节值均允许。
- 12 字节 GCM nonce：前 4 字节为 0，后 8 字节为从 0 开始、每条记录递增 1 的
  方向独立序号。`uint64` 耗尽前拒绝继续使用，避免回绕复用 nonce。
- AAD = 方向标签 `"LC1 record c2s\x00"` 或 `"LC1 record s2c\x00"`，接在 4 字节
  `sealed_len` 前缀之后。前缀以明文传输并受认证。
- GCM 标签 16 字节；`sealed_len = padded_plain_len + 16`。协议允许的最大
  `padded_plain_len` 为 65,792 字节（`16 + 65,536` 向上取整到 256 的倍数）。
- 每个方向只有一条记录写路径（互斥串行化）；一个读循环按序认证。认证失败、
  长度非法、版式非法或序号耗尽都会终止整条会话，而不是跳过坏记录。

`v2.4.0` 起可在每个 256 字节桶之上随机追加 0..`padding_blocks` 个额外桶；这是
每个端点的发送策略。每记录独立均匀抽样，受原最大记录尺寸约束，最大负载时不再
追加。追加空间是认证加密的零填充，nonce、AAD 和序号规则不变；未开启端点行为
与旧版一致，只随机加长的记录仍可被旧读取端接受。它只降低精确应用长度的可读性，
不隐藏方向、包数量或长期流量模式，也不保证每次抽样都产生不同长度。

`type=9` 是 `CHAFF`：`flags=0`、`stream_id=0`、载荷是被认证的不透明字节，仅用于
填充静默区间，不创建流、不占信用、不改变会话数据和统计。接收端严格忽略合法
CHAFF；其它未知类型或带流 ID/标志的 CHAFF 会使会话失败。空闲 cover 由
`idle_cover_ms` 开启（关闭为 0，否则 100..60000 ms）：每方向在自己的发送连接
上，若连续静默达到 `[idle_cover, 2×idle_cover)` 的随机时长则发送一条随机
16..256 字节载荷的 CHAFF；真实写成功会重置静默计时。它是有界、可选的粗粒度
掩护，不是伪装成浏览器流量或恒定速率传输；开启时两端都应使用 `v2.4.0+`，旧端
不知道第 9 型，会将 CHAFF 视为未知帧。字段持久化、热切换与验证见
[TRANSPORTS.md](TRANSPORTS.md)。

### 4.1 `browser` 协调档（当前 `main` 实验增量）

这不是第三版线协议：没有新帧类型、magic、ALPN、握手或密钥派生。两端都配置
`lc_traffic_profile: "browser"` 时才组合使用原有 `CHAFF` 和以下发送策略：

- 每个真实帧前等一个独立的 CSPRNG 抽样延迟 `[0, lc_jitter_ms]`，再加密写出。
  它只平滑/扰动记录提交时间，不延迟认证读取，不重排记录，也不改变信用协议；
  `CHAFF` 不额外等待抖动。高负载时逐记录累积延迟可能明显降低吞吐，本增量
  未测吞吐或时延分布。
- 每方向首个非 `CHAFF` 帧之前发送 `lc_opening_padding` 条认证 `CHAFF`，载荷
  为随机 16..2048 字节；之后不重复。它受 AnyTLS 首段填充思路启发，不是
  AnyTLS 线兼容实现，也不填充固定的 169/206/37 字节握手。
- 空闲掩护仍用 `[idle,2×idle)`，每次随机发送 1..`lc_chaff_burst` 条 `CHAFF`，
  每条载荷独立随机 16..2048 字节，并继续按 256 桶加密追加随机桶。真实写重置
  计时；若突发跨越真实写，写锁串行化记录但突发中剩余条数不取消，可能增加
  突发附近的掩护量。旧 `legacy` 档保留每条 16..256 字节、每次一条的原行为。

所以完整档位应端到端同步启用；仅一端 `browser` 可能向旧对端发送其不认识的
`CHAFF`，或者收不到对方对称掩护。当前没有能力位协商。省略档位的旧配置按
`legacy`，不会自动升级。这些都是有界统计整形，不声称抓包拟合浏览器或抵抗
先进流量分类。

### 4.2 PING/PONG 控制帧（`v2.18.0`）

这是 LC-1 记录层的向后不兼容的实验扩展，不改变握手版本号、magic、套件或
密钥派生。新增两种单帧控制消息，用于确认一条已经完成 LC-1 身份认证并获准
进入会话的中继连接仍可双向收发：

| type | 名称 | 方向 | 形状与语义 |
| ---: | --- | --- | --- |
| 10 | `PING` | 客户端 → 服务器 | `flags=0`、`stream_id=0`；载荷恰为 16 字节不透明 nonce。 |
| 11 | `PONG` | 服务器 → 客户端 | `flags=0`、`stream_id=0`；载荷恰为被确认的 16 字节 nonce。 |

- 两种帧各自受原记录层 AES-256-GCM 与方向序号保护，不能独立于认证会话发送。
  `PING` 不要求服务器执行任何外部网络操作；服务器准入并验证帧形状后返回
  `PONG`，回应仍为加密记录。
- 客户端只在等待自己探针响应时接受 `PONG`；实现只保留一个有界槽位，未请求
  或重复的合法 `PONG` 可以丢弃，不阻塞记录读取循环、不建立流、不占信用。
  若将这种响应作为探针结果，必须与本次生成的随机 nonce 完整比较；不能以仅
  收到任意 `PONG` 作为成功。探针超时或取消后关闭整个诊断会话。
- 错角色（客户端发 `PONG` 或服务器发 `PING`）、非零 `flags`/`stream_id`、
  长度不是 16 字节、以及服务器未准入时的 `PING` 均属协议错误，按原规则终止
  会话。这是严格新增帧校验，不是可忽略的未知类型。
- 普通旧版 `v2.18.0` 以前的客户端不会主动发送这两型，旧中继无须改动即可
  继续代理数据。但新探针向旧中继发送 `PING` 时会被旧实现视作未知类型并断开
  （旧客户端也可能收到不符合旧规则的 `PONG`），所以**不支持该扩展的服务器
  不能视为支持 `lc probe`**。没有能力位协商；不要把附加帧描述成自动兼容所有
  旧服务器或已将协议版本升级到 2。

实现备注（`v2.2.0` 起的 Go 记录层，不改变线上格式）：发送端从 `sync.Pool` 取一个
足够容纳最大记录的缓冲，在四字节长度前缀后原地完成头部序列化、填充清零、GCM
加密并一次写出；只有写出成功才递增发送序号。GC 可随时丢弃池中缓冲，因此池是
内存缓存而不是状态或性能保证。接收端仍为每条返回的 `Frame.Payload` 分配独立的
密文/明文复用缓冲，并在同一缓冲上原地认证解密；调用方仍然拥有该载荷直到不再使用。
两端的原地操作都依赖 Go `cipher.AEAD` 对 `dst == plaintext[:0]` /
`dst == ciphertext[:0]` 的别名保证。单元测试覆盖空载荷、分桶边界、最大载荷以及
多条记录连续往返。发送方把 AEAD 的 nonce/AAD 暂存区也放在连接内，避免每次
调用因接口参数逃逸而分配。一次 Linux amd64 / Go 1.24 GitHub runner 的
`-benchmem -benchtime=300ms` 观测为：16 KiB 发送 `3132 ns/op`、
`5230.71 MB/s`、`0 B/op`、`0 allocs/op`；接收 `5192 ns/op`、`3155.58 MB/s`、
`18436 B/op`、`2 allocs/op`（接收返回的载荷仍拥有自己的缓冲）。这些数字是
隔离的记录层微基准，会随硬件与调度变化，不是端到端吞吐、延迟或抗封锁结论。

## 5. 流复用与帧

流 ID 是正整数。客户端发起流时从 1 开始每次加 2；服务器不能发起代理流。一条流
被 REMOVE/RESET 后其 ID 不复用。TCP 流与 UDP 关联共用此 ID 空间。

| type | 名称 | 方向 | 载荷与语义 |
| ---: | --- | --- | --- |
| 1 | `OPEN` | C→S | SOCKS5 风格目标地址；请求连接 TCP |
| 2 | `DATA` | 双向 | TCP 字节，受每流信用窗口约束 |
| 3 | `FIN` | 双向 | 发送方向字节流结束，可半关闭 |
| 4 | `RESET` | 双向 | 异常终止原因，字符串发送时截断到 256 字节 |
| 5 | `WINDOW_UPDATE` | 双向 | 恰好 4 字节无符号增量，归还接收信用 |
| 6 | `UDP` | 双向 | 见 §5.4 |
| 7 | `OPENED` | S→C | 上游就绪，确认对应流可以开始传输 |
| 8 | `OPEN_UDP` | C→S | 建立 UDP 关联，无载荷 |
| 10 | `PING` | C→S | `v2.18.0` 实验控制帧；16 字节 nonce，不承载代理流 |
| 11 | `PONG` | S→C | `v2.18.0` 实验控制帧；服务器准入后回显 nonce |

### 5.1 打开与关闭

1. 客户端登记新流并发送 `OPEN` 目标（或 `OPEN_UDP`）。
2. 服务器 `OPEN` 解析目标、拨号 TCP；`OPEN_UDP` 绑定本地 UDP 套接字。仅成功后
   才发 `OPENED`；失败发 `RESET`（例如 `connect failed` / `udp bind failed`）。
3. 客户端 `OPEN`/`OPEN_UDP` 等待 `OPENED` 后才报告 SOCKS 成功；本地打开超时
   会 `RESET`。迟到的 `OPENED` 不会复活已终止流。
4. `DATA` 仅允许 TCP 流，累计未归还数据不得超过 256 KiB 初始信用。接收方交付
   n 字节给上层后，发送增量 n 的 `WINDOW_UPDATE`；信用超过初始窗口视为协议错误。
   发送方按对方信用切片，单次 `Write` 最多发 16 KiB 的 DATA。
5. `FIN` 只结束该方向。接收方必须按序交付此前 DATA，再让读取返回 EOF；重复 FIN
   或 FIN 后 DATA 在活动流上是协议错误。TCP 实现将 FIN 对应到上游/本地套接字的
   `CloseWrite`，所以可以半关闭后继续接收对向数据。
6. `RESET` 立即唤醒读写等待者并释放流；本地未正常双向结束就 `Close` 也会发送
   RESET。终止后的流数据被忽略；终止状态不能重新打开。

未知流 ID 上除 `OPEN`/`OPEN_UDP` 外的迟到帧被忽略；服务器收到角色不允许的帧、
重复活动流 ID、错误类型的数据（如 UDP 帧落在 TCP 流）等会终止整个会话。

### 5.2 地址编码

`OPEN`、UDP 目标/来源复用 SOCKS5 地址格式：

- ATYP=1：4 字节 IPv4；ATYP=4：16 字节 IPv6；ATYP=3：1 字节域名长度（1..255）
  后跟域名。末尾都是 2 字节端口。
- `OPEN` 端口不得为 0，载荷必须恰好是一个地址，不允许多余字节。
- 域名不在这里做 DNS 解析；由服务器拨号/解析。TCP 目标来自本地 SOCKS 请求。

### 5.3 信用与终止

初始发送/接收信用均为 262,144 字节。窗口更新由实际读取触发，不由收到 DATA
自动触发，因此本地应用不读时背压会传回发送方。信用不是拥塞窗口：没有 RTT
采样、丢包恢复或带宽估计；可靠传输与拥塞控制依赖外层 HTTP/2/TCP。任何记录
写入失败通常使整条会话失败，相关流被唤醒并终止。

### 5.4 UDP 关联

- 客户端等待 `OPENED` 后，本地 UDP 套接字只接受来自 SOCKS 控制连接对端 IP
  的报文；首个合法数据报锁定其 IP 和端口，其它来源被丢弃。
- 客户端接收的 SOCKS5 UDP 数据报必须以 `00 00 00`（RSV、RSV、FRAG=0）开头。
  FRAG 非 0 不支持且丢弃；随后是目标地址和数据。
- C→S 的 `UDP` 帧载荷为“目标地址 || 数据”。服务器按每帧目标解析并发送到该
  目的；S→C 的 `UDP` 帧载荷为“服务器观察到的来源地址 || 数据”。客户端验证
  来源地址编码后再加上三个零字节 RSV/FRAG；这里按实现直接转发服务器给出的
  来源地址，由本地 SOCKS 应用解析，目标为已锁定的本地对端。
- UDP 流不应用 TCP 的信用/重传状态机，发送走无可靠保证的 `UDP` 帧。服务器
  向客户端交付时使用有界队列（256 条），满时丢弃；极端大包加地址头后超过帧
  载荷上限也会被丢弃。
- 关联是尽力而为：不保证顺序、到达、去重或保活；控制 TCP 关闭、会话关闭或流
  RESET 都会结束关联。`v2.23.0` 可在本地 SOCKS5 接入处选择性要求 RFC 1929
  用户名/密码后才会转发 CONNECT 或打开 UDP 关联；该握手属于 SOCKS5 适配层，
  不写入 LC-1 帧，也不对每个 UDP 数据报认证。FRAG 分片和绑定到指定客户端
  地址的强制约束仍不在当前实现中；各传输的 UDP 可靠性边界保持不变。

## 6. v2.3.0 起的外层载体

`transport` 在 `server.json` 和 `client.json` 中由 `mode`、`path`、
`fingerprint` 组成；省略时归一化为 `https`、旧 `stream_path`、`golang`。
服务端只为当前选定的一个载体路由，客户端 `server_url` 跟随 `path`。

| mode | ALPN | 初始请求 | 之后在线上的字节 |
| --- | --- | --- | --- |
| `https` | `h2` | H2 `POST path`，octet-stream | H2 DATA：LC 握手与记录 |
| `grpc` | `h2` | H2 `POST path`，`application/grpc` | 每个消息为 `00 || u32be(len) || payload`，payload 串接成 LC 字节流 |
| `ws` | `http/1.1` | H1 `GET path` + `Upgrade: websocket` | RFC 6455 二进制帧，掩码规则见下 |
| `httpupgrade` | `http/1.1` | H1 `GET path` + `Upgrade: httpupgrade` | 101 后原始 LC 字节流 |

第 6 节表中的四种 TCP 载体都使用第 2 节的短期 Ed25519 票据；
`Authorization` 由服务器统一解析，
接受 `Bearer LC1 …` 和旧版裸 `LC1 …`。默认 `https+golang` 为兼容旧中继继续
发送裸凭证；其它组合发送 Bearer。票据、路径、方法、内容类型、HTTP 版本与
Upgrade/ALPN 必须与当前模式一致，成功后才回 200 或 101 并进入 LC-1 握手。
`v2.9.0` 的 `quic` 不使用该 HTTP 票据或路径：QUIC 外层由 TLS 1.3 证书校验，
随后直接在双向流内进入同一 LC-1 握手，由内层固定服务端 Ed25519 身份并认证
客户端。它的外层格式见 [TRANSPORTS.md](TRANSPORTS.md) 的 `quic` 小节。

- gRPC 风格分帧：发送端一条消息的载荷不超过 32 KiB；接收端拒绝压缩标志非零或
  载荷超过 4 MiB 的消息。没有 protobuf、压缩或 gRPC status trailer。外层流量
  计数按解出的载荷字节统计，不含 5 字节头；内层 LC 记录格式不变。
- WebSocket：客户端到服务器的二进制帧必须掩码，反向不得掩码；发送每帧最多
  32 KiB，接收单帧上限 16 MiB。仅 FIN=1 二进制消息、Ping/Pong/Close；不支持
  分片、文本或扩展。Ping 自动回 Pong，Close 结束字节流。计数针对 WebSocket
  解帧后的字节（不含掩码与帧头）。
- HTTP Upgrade：无额外帧，101 响应后的 TLS 字节直接进入 LC。`v2.3.0` 新增的
  gRPC/WebSocket/HTTP Upgrade 三种 TCP 载体均使用 TLS 1.3；H1 模式仅提供
  ALPN `http/1.1`，不协商 h2。

这些是可观察的传输外形，不是新的 LC 密码套件，也不是 REALITY、QUIC、
多级混淆或通用 gRPC/WebSocket 服务。`v2.9.0` 的 `quic` 是另外的 UDP 载体：
使用 quic-go、TLS 1.3 与专用 ALPN `lc-quic-v1`，在一条双向 QUIC 流上运行
同样的 LC-1；不使用 HTTP 票据/路径，不是 HTTP/3、原生 Hysteria2 或 LC 新密码
套件。`v2.4.0` 在同一传输配置中增加记录层随机
填充与可选空闲 cover。详细参数、六种 TLS ClientHello 档和热切换限制见
[TRANSPORTS.md](TRANSPORTS.md)。

`v2.13.0` 在 `quic` 模式下可选一层默认关闭的 lc 自有 UDP 包信封；它不是
新的 LC 套件，也不改变 TLS/QUIC 的握手或流内记录。启用 legacy `salamander` 时，
BLAKE2b-256 对固定域标签与去空白后的共享密码派生密钥，外层数据报为
`nonce(12) || ChaCha20Poly1305_ciphertext_and_tag`，内含
`padding_len(1) || QUIC_datagram || random_padding(0..3)`；开销 29..32 字节，
每次加密取随机 nonce，认证或长度检查失败的 UDP 数据报在交给 quic-go 前丢弃。
该层不改变 LC-1 握手与记录，不提供额外身份、前向保密或独立防重放保证；TLS 与
内层认证仍是安全边界。默认 `none` 保持普通 QUIC 线上格式。详见
[TRANSPORTS.md](TRANSPORTS.md#实验性可选的-quic-包信封v2130)。

`v2.29.0` 增加可选的 `salamander-native` 档，只复现上游 Salamander 的
UDP 外层掩码：`salt(8) || (QUIC_datagram XOR cyclic(BLAKE2b-256(PSK || salt)))`。
盐每次发送随机生成，固定外开销 8 字节，无填充、标签或独立认证；只有超过 8
字节的外层数据报才会解掩码，错误 PSK 或损坏字节由 QUIC TLS 拒绝。包层本身
不改变 LC-1 握手、记录、身份或调度。
它与 legacy 档都要求 `quic` 模式及两端匹配配置，默认仍为 `none`。同格式不等
于 Hysteria2 节点兼容，后者还需要本项目未实现或未声称的原生协议。来源、密钥
范围与测试边界见 [TRANSPORTS.md](TRANSPORTS.md#实验性可选的-quic-包信封v2130)。

## 7. 实现状态

本仓库实现上述 v1 的客户端、服务器、TCP CONNECT 与 UDP ASSOCIATE、第 6 节
的四种 TCP 外层载体、`v2.9.0` 新增的 QUIC/UDP 载体，以及仅用于 TCP 载体的
六种客户端 TLS 指纹；记录层随机额外填充与空闲 cover 对五种载体都生效。
QUIC 只使用 Go TLS 指纹。默认 SOCKS5 UDP 关联仍封装在 LC 可靠记录内；
`v2.25.0` 增加两端同时显式开启的实验性 RFC 9221 原生 QUIC DATAGRAM 关联，
不改变 TCP、LC-1 记录或默认路径；可选 QUIC 包信封只包裹外层数据报。
`v2.29.0` 在其中增加与上游 Salamander 数据报同格式的盐值 XOR 档，但未把它
扩展成完整 Hysteria2 节点兼容。未实现
多路径调度、0-RTT、自有拥塞控制实验、REALITY 式借用
站点、恒定速率流量、自适应整形或经过验证的抗主动探测伪装。CI 对不同架构只做编译测试，
原生回环测试运行在 GitHub 提供的 Ubuntu amd64 runner 上；Android 及其它架构
只做交叉编译与归档检查，真实硬件运行兼容性应在部署前自行验证。

### 7.1 原生 QUIC 数据报的应用层分片（`v2.30.0`，实验性）

这是 RFC 9221 原生 UDP 通道内部的可选消息格式，不是 LC-1 可靠帧、QUIC
握手分片、IP 分片或 Gecko 线协议。`transport.lc_quic_datagram_fragment_size`
为 `0`（默认）时不产生或接收 `LC1F`。非零 `128..1200` 须同时启用
`lc_quic_datagrams` 且载体为 `quic`；两端均须启用，阈值不协商。发送端仅在
完整 `LC1D = "LC1D"(4) || association_stream_id(uint64 大端) || payload`
超过阈值时拆分，对其整个字节串切片，不做独立压缩、加密、认证或填充：

```
"LC1F"(4) || message_id(uint64 大端) || index(uint16 大端) || count(uint16 大端)
|| fragment_bytes
```

头固定 16 字节；`message_id` 每条连接非零递增，片数至少 2，索引从 0 开始，
最大线上限为 F 时每片载荷至多 `F-16`；最多 65,548 字节的 `LC1D` 在最小值
128 下产生 586 片。每片是单独的不可靠 QUIC 数据报，受同一 QUIC TLS 连接
保护；外层包信封仍包裹每个分片数据报。

`v2.35.0` 的 `transport.lc_quic_datagram_fragment_redundancy` 默认 `0`，
允许在合法分片配置下取 `1` 或 `2`。非零时发送端为每个已分片消息的每个
`LC1F` 紧邻发送总计 `1 + redundancy` 份相同字节（最多三份），不改变帧头、
消息号、索引、片数或阈值，也不拆分或复制未超阈值的 `LC1D`。冗余只控制本端
发送，不需两端同值；接收端仍须启用分片。每个副本是独立 QUIC 数据报并各自
计入外层记录计量，额外副本增加发送字节和拥塞负担，不提供确认、重传、FEC、
反馈或自适应冗余；突发可同时丢掉一份分片的全部副本，任一索引没有任何副本
到达时仍丢弃整条消息。

接收端按消息号、片数和索引仅缓存
最多 32 条未完成消息，每消息最多 586 槽位，未完成消息自首个到达分片起保存
5,000,000,000 ns（五秒）；不续期，过期项在后续分片到达时清理，槽位满时
淘汰最早创建的未完成消息。重复或越界索引、片数不一致、非正消息号及空片
载荷被忽略；收齐且总长不超过 `65,548` 字节才还原原始 `LC1D`。分片丢失时
整条应用消息不交付，无重传、确认、排序保证或通知。

`v2.35.0` 接收端另按消息号保存最近完成的至多 256 条记录，每项自完成时
起保留五秒；新分片到达时用同一单调时钟回收两类过期项，完成记录超限时
淘汰最早完成项。完成窗口内的同号后续片（包括乱序到达的冗余副本）直接
忽略，未完成表内同索引的副本不推进重组。故最后一片先到、其它片副本随后
到时不会再次交付整条消息，也不会留下多余未完成项；该行为不依赖发送端
打开冗余，但只有 `v2.35.0` 及以上接收端有此窗口。它是内存有界的近期
去重，不是永久已见集合或恰好一次语义：窗口过期或记录淘汰后，若相同消息号
的完整分片组再次到达，仍可能重组并交付。未新增跨会话状态、消息确认或
协议版本协商。每片及每个成功发送的副本独立计入外层记录计量，业务载荷
及配额仅在原有成功路径计入。此格式不提供新的密码学或流量
分析保证，也不是 Gecko、Brutal 或完整 Hysteria2 互操作。
