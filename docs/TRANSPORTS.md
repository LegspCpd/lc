# 外层传输、TLS 指纹与边界（v2.3.0–v2.4.0）

`v2.3.0` 把“LC-1 会话”和“如何把字节送到对端”分开。内层仍是
[LC-1 v1](PROTOCOL.md)：Ed25519 双向身份、X25519 握手、AES-256-GCM 记录以及
多路 TCP/UDP 都未改变；新增的是外层载体（carrier）和客户端 TLS ClientHello
配置。它们是本仓库自己实现的传输方式，不是对其它代理项目的代码复制或原生
协议兼容层。

## 1. 四种外层载体

外网始终是真实 TLS 1.3，服务端证书与私钥仍由运营者提供的文件决定。载体只控制
TLS 之内的请求形状与分帧：

| `transport.mode` | TLS 之上 | 鉴权头 | 适用场景 |
| --- | --- | --- | --- |
| `https`（默认） | HTTP/2 `POST`，请求/响应体是 LC 记录字节流 | `https` + `golang` 保持旧版裸 `LC1 …`；其它组合用 `Bearer LC1 …` | 兼容旧配置，标准 HTTPS 反向代理 |
| `grpc` | HTTP/2 `POST`，`application/grpc`，每个消息前有 gRPC 风格 5 字节头 | `Bearer LC1 …` | 只接受 HTTP/2 与 gRPC 内容类型的路径 |
| `ws` | TLS 1.3（ALPN `http/1.1`）→ HTTP Upgrade → RFC 6455 二进制帧 | `Bearer LC1 …` | 只允许 H1 Upgrade 的 WebSocket 路径 |
| `httpupgrade` | TLS 1.3（ALPN `http/1.1`）→ HTTP `Upgrade: httpupgrade` → 原始字节流 | `Bearer LC1 …` | 支持自定义 Upgrade 的 H1 路径，帧开销比 WebSocket 少 |

要点：

- **一次只选一个载体。** 服务器按当前 `mode + path` 接受新连接；同一路径的其它
  合法 HTTP 方法或内容类型走 cover/404。旧连接不因热切换被驱逐，关闭后重新
  连接就必须使用新设置。
- **路径共用。** 四种模式都使用配置的同一入口路径。`transport.path` 省略时取
  旧 `stream_path`（服务端）或 `server_url` 的路径（客户端）；最终都会归一化。
  路径必须以 `/` 开始，最长 1024 字节，不含空白、控制字符、`?`、`#` 或 `\`。
- **别名。** `h2`、`http2` 归一化为 `https`；`websocket` → `ws`；
  `http-upgrade` → `httpupgrade`；`go` → `golang`。配置保存后端内值，客户端
  `server_url` 也会改成与 `transport.path` 一致。不需要在 URL 后面再拼一次路径。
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

1. 选择 `HTTPS · H2`、`gRPC · H2`、`WSS · WS` 或 `HTTP Upgrade`，选 TLS 档与
   入口路径；点“应用传输设置”。
2. 成功后设置写入 `panel.json`，同步到 `server.json`，并立即作用于中继的新连接。
   概览下方四行 `accepted` 是该进程生命周期内各模式接受过的外层连接数，`active`
   是当前仍存活的相应外层处理器；重启后归零。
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

填充与 cover 在记录层生效，因此对四种载体一致；两条设置独立，可只开一种或都关。
切换后现有会话保留旧设置直到关闭，新会话使用新设置，客户端需重新下载 bundle
并重启。它们不改变外层 ALPN、HTTP 形态、证书或 uTLS 指纹，也不替代 REALITY、
Salamander 等协议级设计。

## 4. 可以期待什么，不能期待什么

- **有实际变化的观察面。** 默认 HTTPS 是 h2 内容流；`ws` 有标准 HTTP/1.1
  WebSocket 握手和掩码二进制帧；`httpupgrade` 只有一次 H1 Upgrade；
  `grpc` 有消息边界；非 Go 档的 ClientHello 扩展顺序、密码套件与 key share
  形状也不同。TLS 内的 LC 记录仍加密，外层不额外加密。
- **不是“套一层就隐身”。** 服务端仍是持有证书的 TLS 终点；新指纹不会隐藏 SNI/IP，
  不创建域前置或借用真实网站的证书链，也不让主动探测自动看起来完全像该浏览器。
  `v2.4.0` 的随机记录加长和静默期 CHAFF 只是可选粗粒度掩护，不改变握手时序，
  也不把活跃流量伪装成浏览器。`https` 和 `grpc` 都要求 h2；`ws` 的 H1 ALPN 与桌面浏览器
  常见同时提供 h2/h1 的行为也有差异。uTLS 预设版本会随浏览器演化过时。
- **没有移植的原生协议。** 本项目没有 VLESS/VMess/Trojan/Shadowsocks、REALITY
  的临时认证/目标借用、Hysteria 的 QUIC/UDP 拥塞控制、Salamander 混淆，也没有
  多级混淆或 CDN 自动部署；LC 的额外填充与 CHAFF 不是 Salamander 的移植或等价
  替代。不能假装这些节点的原生客户端可以直连。参考项目仅
  用于研究其工程取舍，LC 的认证与所有权仍在自己的内层协议。
- **抗封锁有效性未证明。** 代码级测试只能证明所选模式能互通、拒绝错误帧和保持
  原有认证逻辑；没有第三方测量、真实网络对抗评估或性能基准来证明更高的穿透率、
  隐蔽性或速度。合规与风险评估应由部署者根据所在网络自行完成。

## 5. 验证与排错

远端 CI 在 Ubuntu amd64 上构建并原生执行全矩阵：四种载体 × 六种指纹的 24 个
组合，每个组合通过回环 TLS 1.3 测试服务器完成 SOCKS5 CONNECT、写 144 KiB 以上
数据、半关闭并逐字节核对 TCP 回显；覆盖 HTTP/2、uTLS、真正的 WS 掩码/帧与 H1
Upgrade，不是只测归一化函数。独立单测覆盖 gRPC 分帧/压缩拒绝/超大消息、WS
掩码/fragmentation 拒绝与 ping/pong、路径/别名拒绝和关闭后响应投递竞态；面板
新增整形检查覆盖随机填充的尺寸包络与旧读取端兼容、静默 CHAFF、非法帧拒绝、
四种载体的端到端启用测试，以及面板字段校验、持久化与 bundle/重启恢复。
其它 Linux/Android
架构仍只是交叉编译与发布验证，详见 README。

排错先看 `lcd` 日志或客户端错误：TLS 版本/ALPN 不匹配通常是中间代理终止了
HTTP/2 或强制 HTTP/1.1；H1 Upgrade 需要代理显式保留升级头；`grpc` 可能被通用
gRPC 网关当作不完整服务；`golang` 档是最保守的互操作基准。用 `golang` 档先
验证模式与路径，再切浏览器档，可区分载体问题与指纹握手问题。
