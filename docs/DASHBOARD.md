# lcd：LC-1 Web 控制台（预览版）

`lcd` 是一个进程内的管理面 + 中继数据面。它把 LC-1 身份生成、客户端准入和
实时会话统计放进一个可执行文件，浏览器资源由 Go `embed` 打进二进制。它不启动
Docker、Node、数据库或面板代理，也不是第三方代理内核的管理前端。

## 进程与端口

| 监听 | 默认值 | 用途 | 暴露面 |
| --- | --- | --- | --- |
| Public relay | `:443` | TLS 1.3 + 当前 `transport.mode` 的 LC-1 中继与 cover | 公网，需要客户端可达 |
| Admin panel | `127.0.0.1:2095` | 明文 HTTP 管理页面和 `/api/*` | 仅本机；远程用 SSH 本地转发 |

两个服务由同一个 `lcd` 进程管理；任一监听异常退出，进程进入关闭流程并返回非零。
`SIGINT`/`SIGTERM` 有 10 秒优雅关闭窗口。面板不是公网 HTTPS 服务，部署者不得
把 `-panel-listen` 改成 `0.0.0.0` 后直接暴露；需要反向代理时由可信网关终止 TLS
并把管理面置于认证/访问控制之后。预览版不附带该反向代理配置。

`v2.3.0` 起公网中继默认仍是 HTTPS/HTTP2，也可由管理员在面板切换为 gRPC 风格
分帧、WebSocket 或 HTTP Upgrade。模式、路径与客户端 TLS 指纹一起保存在
`server.json`；这是传输外形选择，不是新增 LC 密码套件。详见
[TRANSPORTS.md](TRANSPORTS.md)。

`v2.4.0` 起同一面板还可设置每个记录随机追加的 256 字节块数
（`padding_blocks`，0..64）与静默期 cover（`idle_cover_ms`，0 或
100..60000 ms）。两者默认 0；与载体设置一起热应用到新会话并写入下载 bundle。
空载/静默掩护不是恒定速率流量，详见 [TRANSPORTS.md](TRANSPORTS.md)。

`v2.2.0` 起根用户可以运行 `scripts/deploy.sh`（通常经 `curl … | sudo env
LC_HOST=relay.example.com sh`）完成 systemd 主机部署。它把发布版二进制装到
`/usr/local/bin`，以无登录系统账户 `lc` 运行 `lc.service`，环境文件为
`/etc/lc/lc.env`，数据目录为 `/var/lib/lc`。服务仅保留 `CAP_NET_BIND_SERVICE`
能力并启用只读系统文件系统、私有临时目录等限制，数据目录是唯一持久写入点。
首次部署写入默认端口 `:443` 与 `127.0.0.1:2095` 及传入的 `LC_HOST`；再次部署
保留该环境文件和全部持久状态。部署脚本不适用于 Android/Termux 或没有 systemd
的容器，且不会把面板暴露到公网；详细覆盖变量、健康检查、SSH 隧道和卸载步骤见
仓库 README 的“一键部署为 systemd 服务”。

`v2.10.0` 起增加了非特权部署档：`scripts/deploy-rootless.sh` 以普通登录用户把
同一套二进制安装到 XDG 用户目录，默认监听公共 `8443/tcp+udp` 和回环
`127.0.0.1:2096`，并用 `lc-user` 管理背景进程或 `systemd --user`。它不是另一套
协议：`lcd` 默认 `-profile root`（也读 `LC_PROFILE`，空值等价于 `root`），
`deploy-rootless.sh` 显式传 `-profile rootless`。`root` 指 root-assisted 部署
档位，不表示受限服务账户 `lc` 的进程 EUID 为 0。rootless 模式拒绝 EUID 0，
要求公开中继与面板监听端口都在 `1024..65535`，并在加载持久化配置后再次验证
保存的中继端口，防止篡改环境把已有 rootless 状态切到特权端口。它仍使用相同的
TLS 证书路径、LC-1 握手、管理员认证与客户端；自定义证书仍写在环境文件中，
不是浏览器上传项。普通用户部署、升级、日志与带标记保护的卸载边界见仓库 README。

公开的 `/api/health` 以及登录后的 `/api/overview` 返回部署字段：

```json
{"product":"lc","status":"ok","version":"v2.10.0","profile":"rootless"}
```

`profile` 只会是 `root` 或 `rootless`。Web 概览的运行信息区据此显示
“Root-assisted”或“Rootless user”（中文“Root 协助服务化”或“无 Root 用户态”），
方便确认实际使用的部署档；已有会话刷新后仍由服务端 `/api/overview` 给出，不靠
浏览器缓存判断。该字段是运维可观测性标签，**不是认证因子、权限等级或抗审查
证明**；健康接口本来就公开产品与版本，rootless 安装器也用它等待服务就绪。

## 首次启动和状态

```sh
lcd -data-dir /var/lib/lc -host relay.example.com \
    -relay-listen :443 -panel-listen 127.0.0.1:2095
```

首次启动时：

1. 在 `-data-dir` 生成 Ed25519 中继身份 `server.key`、状态 `panel.json` 和
   `server.json`。`stream_path` 是随机 192 位路径，保存在 `panel.json`。
2. 如果未传 `-tls-cert` / `-tls-key`，生成 ECDSA P-256 自签服务器证书
   `fullchain.pem` / `privkey.pem`，有效期 10 年，包含回环名和 `-host`。默认证书
   带 CA 约束，作为客户端 bundle 的私有信任锚；它不是公共信任证书。
3. 装配中继、连接级统计和管理 API。此时尚无管理员密码，也无 LC-1 客户端。

`-host` 在首次启动后固定；后续传入不同 `-host` 会拒绝启动。修改监听地址、证书
或迁移目录前请阅读 `panel.json` 与 `server.json`，并备份整个数据目录。文件权限：
目录 `0700`，`panel.json`、`server.key`、私钥等均按 `0600` 尝试写入。

`panel.json` 保存管理员密码 hash/salt、客户端记录和 **客户端私钥种子**，因此它
是服务器侧机密。面板 API 不会把种子放进列表或概览响应；种子只在创建/轮换成功
响应中出现一次，下载 bundle 时也由已认证管理员读取。浏览器、反向代理和下载
目录都不应留下长期副本。

## 管理员认证

- 首次 setup 请求设置密码：10–128 个 Unicode 字符。`v2.6.0` 起使用 Argon2id
  （19 MiB 内存、2 轮、单通道、随机 16 字节盐、32 字节输出）保存验证器；
  比较使用常量时间。旧版 PBKDF2-HMAC-SHA256 验证器仍可登录，并在成功登录后
  原子升级为 Argon2id，磁盘写入失败则保留旧验证器而不阻断登录。
- 登录成功生成 256 位随机会话令牌，仅保存在进程内存；Cookie 为 HttpOnly、
  SameSite=Strict、12 小时，直接 HTTPS 访问时带 Secure。经 SSH HTTP 隧道访问时
  Cookie 不要求 Secure，因为浏览器看到的是 `http://127.0.0.1`。
- 除 logout 外，受保护 API 要有效会话。写请求还要求
  `X-LC-Request: dashboard`。跨站简单表单不能附加该头，配合 SameSite=Strict
  降低 CSRF 风险；响应不开放 CORS。
- `/api/health`、`/api/auth/status`、setup/login/logout 是公开入口。登录失败
  固定延迟约 180 ms，但没有账户锁定或完整速率限制；不要暴露面板到不可信网络。
- 响应带 CSP（仅 self 脚本/样式/连接）、`X-Frame-Options: DENY`、nosniff、
  no-referrer 等头；API 响应 `Cache-Control: no-store`。

预览版只有一个管理员，不提供多用户、RBAC、OIDC、密码找回或会话持久化。重启后
旧的管理员会话失效，需要重新登录；已持久化的管理员密码仍有效。管理员密码 hash
不是可逆加密，但弱密码仍可离线猜测，建议使用密码管理器生成高强度密码。

## 客户端生命周期

创建客户端时生成独立 Ed25519 密钥对。客户端 ID 是公钥 SHA-256 的前 16 字节的
小写十六进制；种子以 base64 存在服务器 `panel.json`，并写入生成的 `client.key`。

| 操作 | 生效范围 | 持久化 |
| --- | --- | --- |
| 新建 | 立即加入许可集合；下载 bundle 后 `lc client` 可连接 | `panel.json` |
| 改名 | 只修改可读标签 | `panel.json` |
| 停用 | 立即从新票据/内层握手的许可集合移除 | `panel.json` |
| 启用 | 重新加入许可集合 | `panel.json` |
| 轮换 | 生成新 ID/密钥对并替换旧身份；旧 bundle 对新会话失效 | `panel.json` |
| 删除 | 原子删除记录并撤销新会话资格 | `panel.json` |
| 设置到期/并发上限 | 校验并保存可选访问策略；按新策略重新评估仍存活的会话，详见下节 | `panel.json` |
| 下载 bundle | 返回当前身份 zip；已删除/轮换的旧 ID 返回 404 | 不生成服务端文件 |

**普通停用不等于强制断开已有连接。** 中继在每条新会话握手时读取当时允许的
身份；停用、删除或轮换只阻止新会话，不枚举或主动关闭已经认证的在传长会话。
这些旧会话继续到自然结束或 `lcd` 重启；改名完全不影响会话。需要立即断开全部
客户端会话时仍应重启 `lcd`（先确认其他有效身份也需要重新连接）。到期时间和
并发会话上限是单独的主动约束，见下节。

### 到期与并发会话上限

`main` 的面板为每个客户端提供两个**可选的访问策略**：绝对到期时间
`expires_at`（RFC 3339；省略或 `null` 为不限期）与并发会话上限 `max_devices`
（`0` 为不限，范围 `0..64`）。字段名 `max_devices` 沿用接口命名，实际计数的是
已认证的 LC-1 控制会话，**不是物理设备数**：不采集硬件标识，也不限制同一台机器
上的多个浏览器或 NAT 后的多个用户；同一客户端凭据开两条会话就占两个名额。

- 策略属于服务器侧身份记录，保存在 `panel.json`；非零上限才写入
  `max_devices`，设置到期时才写入 UTC 的 `expires_at`，所以未使用这两个功能的
  旧状态文件保持原样。它不写入客户端 bundle、不改变 LC-1 线协议或客户端配置，
  也不需要升级客户端；面板管理的接入点在新会话与策略变更时执行它。独立
  `lc server -config server.json` 不读取 `panel.json`，不执行这些策略。
- **新会话准入**：在客户端身份认证成功之后、接受任何代理流之前，中继在同一个
  临界区检查启用状态、到期时间并预约名额。此时若 `now >= expires_at`，或已有
  达到上限的未撤销许可，就拒绝该会话并关闭它。并发准入与释放串行化，不会因为
  同时重连而超卖名额。外层 TCP/QUIC 连接、失败票据、失败握手和面板管理员会话
  都不占名额；额度用尽也不同于身份被停用或删除。
- **到期与策略收敛到已经建立的会话**：准入时按到期时间为该会话安排撤销；到期
  后中继关闭整个 LC-1 会话并排空、终止其中的代理流。通过 `PATCH` 设置已经过去
  的时间或缩短到期时间会立即撤销超过新期限的已认证会话；把未来期限提前会重排
  仍存活会话的撤销时刻。增加并发名额只增加后续准入空间；降低上限则按准入先后
  保留最早的会话，并撤销超过新上限的较新会话。延期或清除未来期限会重排仍存活
  会话的截止时间；已被撤销的会话不会恢复，客户端需要重新连接。这些操作不需要
  重启 `lcd`。只暂停/恢复、改名、轮换或删除不会触发这个强制收敛路径；若同时
  提交了到期或并发字段，仍会按新策略评估仍存活的许可。
- **边界与可观测性**：这是对 LC-1 已认证会话的准入上限与到期中断，不是带宽
  限速、流量配额、账单级计量或设备指纹。撤销由内存计时器和锁保护的通知通道
  驱动，不是硬实时保证；进程被挂起时也无法在挂起期间执行关闭。撤销后名额即
  释放，被撤销的旧连接可能在后台排空期间短暂仍计入在线统计；完整关闭后才提交
  该会话的流量累计。重启清空进程内的在线会话和许可，但策略仍在；重连的客户端
  受持久化策略约束。到期也不会删除身份或轮换密钥，管理员可修改期限或上限后让
  客户端重连。

客户端 bundle 的 zip 内：

| 文件 | 内容 |
| --- | --- |
| `client.json` | 监听 `127.0.0.1:1080`、服务器 URL、SNI、服务器 Ed25519 公钥、客户端 ID、相对密钥与 CA 路径，以及 `transport.mode`、`transport.path`、`transport.fingerprint`、`transport.padding_blocks`、`transport.idle_cover_ms` |
| `client.key` | 当前客户端 Ed25519 私钥种子（0600 目标权限） |
| `ca.pem` | 服务器当前 TLS 证书（默认自签情况下是信任锚） |
| `README.txt` | 最小客户端启动提示 |

zip 是普通容器，不提供加密保护；bundle 是一组长期凭据。应通过可信通道交付，
客户端侧限制文件访问权限；bundle 的 `ca.pem` 对使用公信证书或私有 CA 链的
部署可能需要调整 `ca_file` 或替换信任锚。修改服务器证书不会自动重新生成已下载
bundle，证书续期后请重新下载或在客户端更新 CA 配置。

切换传输模式、路径或整形参数后，服务器公钥和客户端身份不变，但旧 bundle 的
`client.json` 仍保留旧设置，必须重新下载并替换客户端配置后重启客户端。
切换不会主动中断已经建立的旧会话；新会话必须使用新配置。

LC-1 公钥允许集合由面板持久化记录驱动。`server.json` 初始为无客户端，面板会将
启用记录通过 `ReloadClients` 注入内存；手动修改 `server.json` 的 `clients` 不是
面板工作流的一部分。独立 `lc server -config server.json` 仍使用原有配置文件
语义，不读取 `panel.json`。

## 流量与在线统计

中继保留两类兼容但口径不同的观测。第一类是旧的 observer 钩子：

- `SessionOpened(clientID)`：认证成功的会话建立；
- `SessionClosed(clientID, rxBytes, txBytes)`：会话关闭时提交加密记录层的累计
  方向字节数。

内存中按客户端汇总在线会话数、observer 的 `rx_bytes`/`tx_bytes` 和最后事件
时间。这两个旧字段是会话关闭后才提交的 LC-1 记录累计值，在 gRPC 的长度前缀
被载体适配器去掉之后计数，与下面的 `record_rx`/`record_tx` 同属认证记录边界，
不含外层消息前缀、HTTP、TLS 或传输帧。在会话完成归档且没有后续 CHAFF 的稳定
关闭样本中，同一会话的两套计数应逐方向相等；旧字段不提供活跃快照，前端实时
有效载荷、记录与开销卡片使用新的明细字段。

### 有效载荷、认证记录与开销

新的 `traffic` 与 `transport_usage` 来自每条已认证、已通过准入的会话内部的
记录计量器：

- `payload_rx`/`payload_tx` 是 SOCKS5 会话实际转发的有效应用字节。TCP 只计
  成功写出到流或目标连接的字节；UDP 只计成功写出的数据报长度，不把 SOCKS
  UDP 头部、认证握手或填充算成有效载荷。
- `record_rx`/`record_tx` 是在 LC-1 记录边界成功读出或写出的认证记录字节，
  包括握手、控制记录、填充、`CHAFF` 与认证标签。它不包含 TLS、TCP、UDP、
  HTTP/2、WebSocket、HTTP Upgrade、QUIC 或 gRPC 消息长度前缀等外层字节；
  gRPC 适配器先剥掉五字节长度前缀，再由同一个计数器包住记录层。
- `overhead_rx`/`overhead_tx` 是由对应方向记录减有效载荷得出的协议开销，按
  `max(record - payload, 0)` 计算。读取示例或活跃快照时，两个计数可能来自
  不同的并发完成时刻，因此先分别取快照再作此公式；完成归档后该方向满足
  `record = payload + overhead`。它包含认证签名的开销，不是 CPU 或加密算力
  的度量。

会话通过身份认证和控制通道准入后才开始计量；被拒绝的准入、坏票据、坏证书、
尚未进入 LC-1 记录层的外层连接不计。读取记录时先登记读出的字节，之后才把
成功转发的有效载荷提交给会话；写入时同样只登记成功写出的应用字节，所以活跃
期间负载可能短暂领先其计量快照，上面的截断保证不会出现负开销。并发结束必须
等收发两侧和归档完成；最后从活跃表取出并一次性加入累计值，旧快照不会在结束
后重复计入。运行中改传输只影响新会话，已准入的旧会话仍按其传输结算。

`traffic` 是以上有效载荷、记录和开销各自两个方向的进程累计总量。客户端列表
条目顶层的 `payload_rx_bytes`/`payload_tx_bytes` 与
`overhead_rx_bytes`/`overhead_tx_bytes` 是同一口径的该客户端合计，
`transport_traffic` 则给出该客户端按五种载体的明细。它们由当前公钥派生的
客户端 ID 聚合；**轮换会生成新密钥和新 ID**，所以新客户端条目的历史字节从零
开始，旧 ID 的字节仍计入进程总量与对应传输行，但不会显示在新 ID 或已删除的
旧条目下。旧的 `rx_bytes`/`tx_bytes` 保持同样的按 ID、关闭后归档语义。
独立的 `transport_usage` 按 `https`、`grpc`、`ws`、`httpupgrade`、`quic`
五种载体给出：

- `active`：当前仍存活且已认证的会话数，不是原始 TCP、TLS 或 QUIC 连接数；
- `accepted`：已通过准入并开始计量的会话累计数，含已结束者；同一会话不会因
  状态查询被重复计数；
- `record_rx`/`record_tx`、`payload_rx`/`payload_tx` 与
  `overhead_rx`/`overhead_tx`：该载体的会话累计，规则同上。

每个传输的 `active` 是读取快照时仍在进行中的会话，`accepted` 是其历史起点
计数；累计字节则包括活跃会话已结算的部分与已归档会话。没有流量的已知传输
显示零，不能据此推断其当前可用性。`transport_usage` 不按客户端或 TLS 指纹
拆分，也不记录目标地址、DNS、URL、有效载荷内容或每连接历史。

这些数字都是单进程内存统计，重启归零，不是账单级计量、流量封顶或持久化配额。
异常终止会丢失尚未提交的观测；管理 API 的未认证请求不产生会话计量。旧
`rx_bytes`/`tx_bytes` 在新会话关闭时仍由原 observer 归档记录累计；它没有
活跃值，认证层逐方向核算和并发对账应以新的 record/payload/overhead 字段为准。

## 生命周期 Webhook（v2.8.0）

控制台可选择一个**默认关闭**的外发 HTTPS Webhook，用于把管理操作通知给外部
自动化。它只出站，不开放新的入站监听，不是聊天机器人、远程命令通道、审计
日志或事件重放服务。完整 URL 可能带有接收端令牌，因此按凭证处理：
`panel.json`（目录 `0700`、文件尝试 `0600`）保存它以便重启后继续使用，但没有
任何 API 返回完整 URL，界面只显示 `https://主机/…`。

### 设置 API

以下接口都要求管理员会话；`PUT`/`POST` 另有 `X-LC-Request: dashboard`。

| 方法与路径 | 行为 |
| --- | --- |
| `GET /api/notifications` | 返回 `{"notifications": status}`；只有脱敏端点和进程累计计数 |
| `PUT /api/notifications` | 修改并持久化设置，成功后立即用于后续事件；返回同样的 `status` |
| `POST /api/notifications/test` | 启用时排队一个 `notifications.test` 事件并返回 `202`；禁用返回 `409`，队列关闭或异常返回 `503` |

`PUT` 请求只接受以下字段，未知字段、空对象以及 `clear_url` 与其他字段混用均为
`400`：

```json
{"enabled": true, "url": "https://hooks.example.com/services/abc?token=write-only"}
```

- `url` 非空，首尾空白会被去掉，保存规范化字符串；它不能为空串。`enabled=true`
  时必须已有存储 URL（可同时提交新 URL，或后续只切换开关）。
- `{"enabled": false}` 停用但保留 URL；`{"enabled": true}` 重新启用；只给
  `{"url": "https://…"}` 可替换尚未启用的 URL，也可替换已启用目标的地址。
- `{"clear_url": true}` 删除 URL 并同时停用。没有其他“删除设置”入口。
- 写入持久化失败返回 `500` 且旧内存设置不变；写入成功后才更新调度器。修改
  目标 URL 会清除上一条目标的 `last_error`，但不会重置进程累计计数。

`status` 字段：`enabled`、`configured`、脱敏的 `endpoint`（未配置时省略）、
`queued`、`delivered`、`failed`、`dropped`、可选的 UTC `last_attempt_at`、
`last_success_at` 和粗粒度的 `last_error`。`queued` 是进程启动以来成功入队的
累计次数，不是当前队列长度；`failed` 是重试耗尽或永久错误后的投递失败数；
`dropped` 包括队列满、禁用/替换目标时丢弃尚未开始的旧任务。2xx 才计入
`delivered`。重启后设置保留，计数与最后一次状态归零。

### 目标校验与出站边界

- 只接受小写 `https://`、长度至多 2048 字节的绝对 URL；拒绝用户信息、片段、
  控制字符、空主机、非法端口和 `localhost`。IP 字面量必须属于公网单播，DNS
  主机名在**每次新建连接时重新解析**并过滤私网、回环、链路本地、组播、未指定、
  文档/基准/保留/过渡等特殊用途地址；只尝试过滤后的公网 IP，防止解析结果指向
  内网或 DNS rebinding。全部为私有地址时失败，不回退到系统代理。
- HTTP 传输显式 `Proxy=nil`，不读取环境代理；最低 TLS 1.2 并执行标准证书与
  主机验证（不提供跳过验证选项）；TCP 拨号 3 秒、TLS 握手 3 秒、响应头 3 秒、
  整次请求 5 秒。启用 HTTP/2 协商但关闭自动压缩和连接复用。
- 不跟随任何重定向，3xx 算失败；响应体只读取至多 4 KiB 后丢弃，不入日志、
  不回显到面板。错误仅报告“网络或 TLS 失败”、`HTTP N` 等粗粒度原因或固定的
  请求构造错误，不拼接可能含令牌的 URL。投递时还会再次要求目标为 HTTPS，
  以防持久状态被手工改成明文 URL。
- 出站目标是 `application/json` 的 `POST`，固定
  `User-Agent: lc-relay-webhook/1`，请求体是下面的 JSON 信封。没有 HMAC/签名
  头、重放保护或接收端鉴权，除 URL 自身可能携带的令牌外不提供额外认证。

一个队列容量 64、单个后台工作者顺序投递；管理 API 不等待 DNS、TLS 或重试。
`Emit` 在队列满时直接记 `dropped` 并返回非阻塞失败，随后事件仍按上述表成功
路径继续；不会等待任务完成。每个任务第一次立即发送；仅 HTTP `408`、`429`、
`5xx` 或网络/TLS 错误最多再试两次，间隔 1 秒、4 秒，总共至多三次。其他 4xx
或 3xx 不重试。同一工作者的重试会延后后续事件；进程退出会取消正在重试/等待
的任务，已入队未投递的事件不持久化、不补发。`POST /test` 的 `202` 只表示入队，
不表示接收端已收到或返回 2xx。正在向旧目标发送的单个请求可能自然完成并计数，
切换目标后尚未开始的旧任务则丢弃。

### 事件

`id` 是随机的 `evt_` 标识，`created_at` 是 UTC RFC 3339 时间，`data` 全部为
字符串。事件在对应操作已持久化并通过中继热加载/回滚检查后触发；失败或无效的
管理操作不发事件。

```json
{
  "id": "evt_0123456789abcdef01234567",
  "type": "client.updated",
  "created_at": "2026-12-29T04:00:00Z",
  "data": {
    "id": "0123456789abcdef0123456789abcdef",
    "name": "Travel laptop",
    "enabled": "false",
    "changed": "name,enabled"
  }
}
```

| `type` | `data` | 触发条件 |
| --- | --- | --- |
| `client.created` | `id`、`name` | 新客户端已保存并激活 |
| `client.updated` | `id`、`name`、`enabled`（`"true"`/`"false"`）、`changed` | 名称、启用状态、到期时间或并发上限至少一项实际变化；`changed` 为发生变化的字段名以逗号连接（`name`、`enabled`、`expires_at`、`max_devices`）；同值更新不发事件 |
| `client.rotated` | `id`（新 ID）、`previous_id`、`name` | 身份已替换并热加载，旧 ID 不再有新建会话资格 |
| `client.deleted` | `id`、`name` | 已删除并撤销新建会话资格 |
| `transport.updated` | `mode`、`fingerprint`、`padding_blocks`、`idle_cover_ms` | 外层传输及整形设置已保存并热切换 |
| `notifications.test` | `message`、`version` | 管理员经测试接口成功入队 |

事件不包含客户端私钥种子、TLS 密钥、服务器公钥/客户端公钥、bundle、bootstrap
token、管理员凭据或 `stream_path`；传输事件故意不发送随机路径。也不发送代理
目标、流量内容或管理员登录/登出事件。通知是尽力而为的元数据提醒，**不用于
撤销授权或事务一致性**；远程投递结果不改变已成功的客户端/传输操作。Webhook
接收端应自行验证来源网络、按 `id` 去重并限制入站权限。

## API 摘要

所有 JSON 响应使用 `application/json`；未知字段和多个 JSON 值会被拒绝，请求体
上限 64 KiB。写请求需 `X-LC-Request: dashboard`，除公开入口外需管理员 Cookie。

| 方法与路径 | 作用 |
| --- | --- |
| `GET /api/health` | 无认证存活与版本 |
| `GET /api/auth/status` | 是否已初始化、当前 Cookie 是否有效 |
| `POST /api/setup` | 首次设置密码；已初始化返回 409 |
| `POST /api/auth/login` / `POST /api/auth/logout` | 登录/撤销当前内存会话 |
| `GET /api/overview` | 版本、运行时长、公网端点、随机路径、服务器公钥、证书 SHA-256 指纹、累计统计 |
| `GET /api/clients` | 排序后的客户端 DTO；不含私钥种子 |
| `POST /api/clients` | 创建；响应含一次性种子 |
| `PATCH /api/clients/{id}` | 修改名称、启用状态、`expires_at` 和/或 `max_devices`；字段与校验如下 |
| `DELETE /api/clients/{id}` | 删除记录并撤销新会话资格 |
| `POST /api/clients/{id}/rotate` | 轮换；响应包含新 DTO 与新种子 |
| `GET /api/clients/{id}/bundle` | 下载当前身份 zip |
| `PUT /api/transport` | 原子校验并切换 `{"transport":{"mode":"…","path":"…","fingerprint":"…","padding_blocks":0,"idle_cover_ms":0}}`；保存到 `server.json` 并热应用到新会话，失败恢复原配置 |
| `GET /api/notifications` | 只读的 Webhook 配置状态与累计投递计数；不返回完整 URL |
| `PUT /api/notifications` | 持久化并热切换通知开关/目标，或 `{"clear_url":true}` 移除目标 |
| `POST /api/notifications/test` | 向当前启用的目标排队测试事件；`202` 仅代表入队 |

`PATCH` 至少给出一个字段：`name` 为合法显示名；`enabled` 为布尔值；
`expires_at` 为带时区的 RFC 3339 字符串或 `null`（清除到期），最多可设为请求
时起 100 年以内，过去时间被接受并按已到期处理；`max_devices` 必须是
`0..64` 的整数（`0` 不限，不接受小数、字符串或负数）。未知字段、多个 JSON 值、
空更新和越界值返回 400。客户端列表/更新响应包含 `expires_at`（仅已设置时）、
`max_devices`（始终给出，0 为不限）和只读派生值 `expired`；`expired` 表示当前
时间已到达期限且不考虑 `enabled`，不是独立的停用开关。`GET` 类查询不会改变
状态。删除返回 204；创建返回 201。API 错误统一为 `{"error":"..."}` 并使用适当
4xx/5xx。预览版没有 OpenAPI 描述、分页、审计日志导出或限速配置项。

## 中继边界与抗审查定位

控制台管理的是原创实验协议 LC-1：外层使用 TLS 1.3 和当前选择的传输载体，再以
短期票据认证；内层为 X25519 + 双方 Ed25519 签名握手、AES-GCM 记录、多路 TCP
与尽力而为 UDP。`v2.3.0` 起提供 HTTPS/HTTP2、gRPC 风格分帧、WebSocket 和 HTTP
Upgrade 四种 TCP 载体，`v2.9.0` 增加 UDP 上的 QUIC 载体（TLS 1.3、ALPN
`lc-quic-v1`、一条双向流承载 LC-1）。TCP 载体支持 Go、Chrome、Firefox、Safari、
Edge、iOS 六种客户端 ClientHello 档；uTLS 只影响客户端 TLS 握手外形，六档不是
六个真实浏览器版本，也没有 Android 指纹档。QUIC 使用 Go TLS，只接受 `golang`
档，不是 HTTP/3，也不在原生的 QUIC DATAGRAM 上转发 SOCKS UDP。默认 cover 只有
简单占位页和 404，可配置反向上游。

它没有伪装成通用 Xray 面板，没有实现 REALITY 借用目标站点、Hysteria 原生协议
或 Salamander 混淆、多级混淆、自适应或全链路流量整形，也没有经证明的抗主动
探测。服务端选择当前唯一的模式；TCP 的四种载体按路径分流，QUIC 不使用 HTTP
路径，因此不能把“同一监听端口”理解为同一路径同时运行多种协议。TLS 指纹由
客户端选择，服务端不能强制或验证某一指纹（仅 QUIC 在配置层要求 `golang`），
也不会因指纹改变而中断已有会话。

因此该版本提升的是**自托管可操作性与身份管理**，不能把“有 TLS、有随机路径、
有自签证书、有假回落页”当作“GFW 无法识别或封锁”的证据。若目标是现实网络中的
稳定可用性，仍需在合规实验环境验证 TLS 指纹、流量分析、主动探测、SNI 阻断和
IP 封禁风险；公开标签与自动化测试通过只说明仓库内的验证状态，不构成抗封锁承诺。

## 已知限制

- 实验性版本：管理面和仪表盘尚未经过独立审计，也未做真实公网/跨单位部署验证。
- 没有自动证书续期、多实例共享状态、数据库、集群、备份恢复 UI 或高可用。
- 在线、有效载荷、认证记录和开销均为单进程内存统计，不含目标级明细、历史
  曲线或持久化；重启归零，崩溃时未提交的瞬时值可能丢失，不能当账单或流量封顶。
- 普通停用、轮换、删除仅限阻止新会话，已有会话可用重启 `lcd` 全部断开；仅到期
  与并发上限会在运行中主动撤销已准入会话，且仍受上节的计时与结算边界约束。
  管理员会话重启丢失；密码没有找回/修改 UI 或锁定策略。
- TLS 证书默认自签 10 年；bundle 中 CA 适配私有/公共 CA 需要人工核对。
- 客户端不随 `lcd` 自动更新；轮换后需分发新 bundle 并重启旧客户端。
- “传输与指纹”中的随机记录加长和静默 cover 是可选粗粒度整形：不能隐藏活跃
  突发、长期体积/方向/速率模式，也不保证抗流量分类。两端均需 `v2.4.0+` 才能
  使用 CHAFF。TLS 指纹只改变 ClientHello，不提供原生浏览器一致性保证。
- 传输模式、路径或整形参数更改后需分发新 bundle；已有会话保留原设置直到关闭。
- Webhook 没有全局速率限制、接收端回执/重放、每事件单独开关或持久化待发队列；
  `last_error` 和计数不能替代外部审计。出站到公网仍会泄露所选接收端、管理事件
  的时间与客户端显示名，敏感命名不应放入标签；接收端不可达时事件可能丢失。
- gRPC 风格载体只有长度前缀分帧，不是完整 gRPC；WebSocket 只支持二进制帧；
  HTTP Upgrade 之后没有额外应用层子协议，均不等同于相应标准生态的通用服务。
- rootless 档只消除部署时对 root 的依赖，不把普通用户进程变成安全沙箱；同一
  UID 的代码仍可访问数据目录内的私钥、身份和配置。它不申请 capabilities，不能
  绑定 1024 以下端口，也不会自动改防火墙、开启管理员 linger 或保证崩溃/重启
  后后台进程自动恢复；管理面仍应只走回环或可信加密通道。`profile` 只是档位
  观测字段，不是额外授权或匿名性证明。
- 全量自动化由 GitHub Actions 执行；公开 Release 代表通过了当次流水线，不等同于第三方安全审计或生产适用性认证。
