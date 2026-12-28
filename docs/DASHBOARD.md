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

- 首次 setup 请求设置密码：10–128 个 Unicode 字符。服务端使用自实现
  PBKDF2-HMAC-SHA256、随机 16 字节 salt、210,000 次迭代；比较使用常量时间。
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
| 下载 bundle | 返回当前身份 zip；已删除/轮换的旧 ID 返回 404 | 不生成服务端文件 |

**撤销不等于强制断开。** 中继在每条会话握手时读取当时允许集合的快照；已建立的
长连接保留它，避免在数据路径上增加逐包锁。停用/轮换后旧会话最多继续到其自然
结束；需要立即断开所有会话时重启 `lcd`（先确认其他身份也需要重新连接）。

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

中继通过 observer 钩子接收：

- `SessionOpened(clientID)`：认证成功的会话建立；
- `SessionClosed(clientID, rxBytes, txBytes)`：会话关闭时提交加密记录层的累计
  方向字节数。

内存中按客户端汇总在线会话数、两个方向累计字节和最后事件时间。计数是进程启动
以来的累计值，不是账单级计量；异常终止可能丢失尚未回调的统计。这里不记录目标
地址、DNS、URL、载荷或每连接历史。在线数表示控制会话数，不是设备数；同一客户端
可以建立多条会话。读取列表时提交的字节才进入累计关闭统计。

传输层另有独立进程累计计数 `transport_usage`，按 `https`、`grpc`、`ws`、
`httpupgrade` 显示 `active` 与 `accepted`（不是按客户端或按 TLS 指纹）。它是
外层载体的连接观察值，不是 LC 记录层流量；统计口径为解出的 LC 载荷字节，不含
各载体的外层分帧。两套计数都不持久化，重启归零。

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
| `PATCH /api/clients/{id}` | 修改名称和/或启用状态 |
| `DELETE /api/clients/{id}` | 删除记录并撤销新会话资格 |
| `POST /api/clients/{id}/rotate` | 轮换；响应包含新 DTO 与新种子 |
| `GET /api/clients/{id}/bundle` | 下载当前身份 zip |
| `PUT /api/transport` | 原子校验并切换 `{"transport":{"mode":"…","path":"…","fingerprint":"…","padding_blocks":0,"idle_cover_ms":0}}`；保存到 `server.json` 并热应用到新会话，失败恢复原配置 |

`GET` 类查询不会改变状态。删除返回 204；创建返回 201。API 错误统一为
`{"error":"..."}` 并使用适当 4xx/5xx。预览版没有 OpenAPI 描述、分页、审计日志
导出或速率限制配置项。

## 中继边界与抗审查定位

控制台管理的是原创实验协议 LC-1：外层使用 TLS 1.3 和当前选择的传输载体，再以
短期票据认证；内层为 X25519 + 双方 Ed25519 签名握手、AES-GCM 记录、多路 TCP
与尽力而为 UDP。`v2.3.0` 提供 HTTPS/HTTP2、gRPC 风格分帧、WebSocket 和 HTTP
Upgrade 四种载体，以及 Go、Chrome、Firefox、Safari、Edge、iOS 六种客户端
ClientHello 档；uTLS 只影响客户端 TLS 握手外形，六档不是六个真实浏览器版本，
也没有 Android 指纹档。默认 cover 只有简单占位页和 404，可配置反向上游。

它没有伪装成通用 Xray 面板，没有实现 REALITY 借用目标站点、Hysteria/Salamander
混淆、QUIC、多级混淆、自适应或全链路流量整形，也没有经证明的抗主动探测。
服务端选择当前
唯一的模式与路径，不能在同一路径同时复用多种协议；TLS 指纹由客户端选择，服务端
不能强制或验证某一指纹，也不会因指纹改变而中断已有会话。

因此该版本提升的是**自托管可操作性与身份管理**，不能把“有 TLS、有随机路径、
有自签证书、有假回落页”当作“GFW 无法识别或封锁”的证据。若目标是现实网络中的
稳定可用性，仍需在合规实验环境验证 TLS 指纹、流量分析、主动探测、SNI 阻断和
IP 封禁风险；公开标签与自动化测试通过只说明仓库内的验证状态，不构成抗封锁承诺。

## 已知限制

- 实验性版本：管理面和仪表盘尚未经过独立审计，也未做真实公网/跨单位部署验证。
- 没有自动证书续期、多实例共享状态、数据库、集群、备份恢复 UI 或高可用。
- 在线/流量为单进程内存统计，不含目标级明细、历史曲线或持久化；重启归零。
- 撤销仅限新会话；管理员会话重启丢失；密码没有找回/修改 UI 或锁定策略。
- TLS 证书默认自签 10 年；bundle 中 CA 适配私有/公共 CA 需要人工核对。
- 客户端不随 `lcd` 自动更新；轮换后需分发新 bundle 并重启旧客户端。
- “传输与指纹”中的随机记录加长和静默 cover 是可选粗粒度整形：不能隐藏活跃
  突发、长期体积/方向/速率模式，也不保证抗流量分类。两端均需 `v2.4.0+` 才能
  使用 CHAFF。TLS 指纹只改变 ClientHello，不提供原生浏览器一致性保证。
- 传输模式、路径或整形参数更改后需分发新 bundle；已有会话保留原设置直到关闭。
- gRPC 风格载体只有长度前缀分帧，不是完整 gRPC；WebSocket 只支持二进制帧；
  HTTP Upgrade 之后没有额外应用层子协议，均不等同于相应标准生态的通用服务。
- 全量自动化由 GitHub Actions 执行；公开 Release 代表通过了当次流水线，不等同于第三方安全审计或生产适用性认证。
