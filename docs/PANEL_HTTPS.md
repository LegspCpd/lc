# 可选的 HTTPS 管理面板（`v2.19.0`；`v2.20.0` 起可选 mTLS；`v2.21.0` 起可选轮询重载）

`v2.19.0` 为 `lcd` 增加一个**默认关闭**的 HTTPS 管理监听。它与原有回环明文
管理端口、管理 API 和 LC-1 中继共用同一进程，但使用独立 listener 和 TLS
配置；它不是新的 LC-1 载体，不改变客户端 bundle、线协议、部署档位或管理员
认证。默认安装仍只有 `127.0.0.1:2095`（rootless 为 `:2096`）的明文 HTTP，
不需要升级后重新配置。仓库仍不自动申请证书、续期、开放防火墙或配置公网
反向代理。

## 启用方式

设置可从命令行或环境文件提供；systemd 部署通过环境文件配置：

| 命令行 | 环境变量 | 作用 |
| --- | --- | --- |
| `-panel-tls-listen` | `LC_PANEL_TLS_LISTEN` | HTTPS 管理监听地址；空值关闭，可写 `host:port` 或 `:port` |
| `-panel-tls-cert` | `LC_PANEL_TLS_CERT` | 独立 PEM 证书链；空值复用中继证书 |
| `-panel-tls-key` | `LC_PANEL_TLS_KEY` | 与证书配对的 PEM 私钥；必须与上述证书成对提供 |
| `-panel-tls-client-ca` | `LC_PANEL_TLS_CLIENT_CA` | `v2.20.0` 起可选的客户端 CA 信任包；非空时 HTTPS 握手要求可信客户端证书，见 [PANEL_MTLS.md](PANEL_MTLS.md) |
| `-panel-tls-reload-seconds` | `LC_PANEL_TLS_RELOAD_SECONDS` | `v2.21.0` 起可选的轮询秒数，`1..86400`；默认/空值/`0` 关闭，见下文 |

只设置监听地址时，HTTPS 入口复用中继的证书与私钥，包括首次启动生成的自签
证书。正式对外使用时建议给面板单独签发受浏览器信任的证书/密钥，减少共享
同一私钥的范围，并让中继与面板使用各自匹配的主机名。也可以复用明确的公信
中继证书；自签证书需要客户端显式信任，不能期待普通浏览器无提示接受。

例如在 rootless 安装的环境文件中保留回环明文端口，同时增加：

```sh
LC_PANEL_TLS_LISTEN=panel.example.com:9443
LC_PANEL_TLS_CERT=/home/user/.config/lc/panel-fullchain.pem
LC_PANEL_TLS_KEY=/home/user/.config/lc/panel-key.pem
```

随后按安装方式执行 `lc-user restart` 或 `systemctl restart lc`，在防火墙或
云安全组只放行所需的 TCP 端口，再访问 `https://panel.example.com:9443`。
rootless 档的 HTTPS 端口必须为 `1024..65535`，由启动时的档位检查约束。
配置了专用证书但未设置监听、只配置证书或私钥其中之一、证书和私钥不能读取
或配对、或端口已被占用时，启动失败而不是回退到未加密的公网入口。

`deploy.sh` 与 `deploy-rootless.sh` 只为**新安装**生成的 `lc.env` 加入 HTTPS
监听、证书、私钥、`v2.20.0` 的客户端 CA 及 `v2.21.0` 的轮询间隔五个空默认项；
升级不会覆盖已有环境文件。新增 HTTPS 监听不会自动修改防火墙。
目标机已有的中继证书若被替换，共享它的 HTTPS 入口也随下次重启使用新证书。

## 可选的显式证书/CA 轮询（`v2.21.0`）

默认 `0` 不启动轮询 goroutine，也不重新读取文件。显式设置
`-panel-tls-reload-seconds N` 或 `LC_PANEL_TLS_RELOAD_SECONDS=N`（空环境值等于
未设置）时，`N` 必须是整数且在 `1..86400`；非整数、负数、零以外的越界值或
未开启 HTTPS listener 的轮询设置都会使启动失败。启用后至少要有一种显式
管理材料：`-panel-tls-cert`/`-panel-tls-key` 必须成对的独立面板证书，和/或
`-panel-tls-client-ca`。只设置监听而复用中继证书、没有任何显式管理材料时，
非零间隔会被拒绝，不会把“轮询开启”悄悄解释为重启整个服务或更新中继证书。

例如在两种部署档各自的环境文件中设置：

```sh
# 独立管理证书和 mTLS 信任包都重载；没有显式 CA 时可只重载独立证书/私钥。
# rootless 请把示例路径换成本用户的私有路径，不要把私钥放进系统目录。
LC_PANEL_TLS_LISTEN=panel.example.com:9443
LC_PANEL_TLS_CERT=/path/to/panel-fullchain.pem
LC_PANEL_TLS_KEY=/path/to/panel-key.pem
LC_PANEL_TLS_CLIENT_CA=/path/to/admin-client-ca.pem
LC_PANEL_TLS_RELOAD_SECONDS=30
```

若省略显式管理证书/私钥而只设置 `LC_PANEL_TLS_CLIENT_CA` 和轮询间隔，服务器
证书继续来自启动时的中继证书（或首次生成的自签证书），只有显式 CA 包被
轮询；中继证书轮换仍需要重启。没有显式 CA 时，重载独立面板证书不新增或移除
mTLS 门禁。独立证书和 CA 都显式配置时，同一轮读取并校验两者；这不是文件
系统原子快照或证书代际配对协议。若证书与 CA 文件分开替换，轮询可能在某轮
读到各自仍合法的跨代组合并发布，直到后续文件到位后收敛；依赖完整 PKI 同步
切换的部署应使用外部事务/停写协调，不能把秒级轮询当同步屏障。

轮询不使用文件系统 inotify，也没有管理 API、管理页按钮、SIGHUP 或 ACK。
每个间隔重新读本轮启用的显式材料：独立证书/私钥经标准库加载，要求配对且当前
叶子证书在有效期内；显式 CA 使用与启动相同的严格 PEM/CA 校验。全部成功后，
一次指针替换发布新的不可变 TLS 配置快照，后续新握手使用它。任一项读取、解析
或校验失败时，本轮不安装任何新内容，记录错误并继续保留完整旧快照，下一间隔
重试。启动仍是严格门禁：启动时文件不可用不会被轮询“救活”。已经建立的 TLS
连接不因快照替换被主动关闭；从 CA 包移除签发者后，旧客户端只会在后续新握手
被拒。没有 CRL/OCSP、单叶子拒绝列表、自动签发/续期、CSR/私钥生成、自动生成
证书代际或到期前告警；若旧材料运行中过期而没有通过校验的新快照，新握手由
标准 TLS 校验自然失败。撤销/轮换时机和文件替换的权限仍由部署者负责。

## 同时运行的两个面

- 新入口复用同一套路由、HTML、API、CSRF 校验和管理员凭据，不复制数据目录。
  明文监听仍然保持运行；本版没有单独关闭明文监听的开关。若启用公网 HTTPS，
  应让 `LC_PANEL_LISTEN` 继续留在回环地址，而不是把明文端口也公开。
- HTTPS 最低为 TLS 1.3，ALPN 提供 HTTP/2 和 HTTP/1.1。Go 的 HTTP 服务负责
  握手和会话，证书校验由访问它的浏览器或客户端完成；仓库不实现 TLS。
- 响应只在请求本身经 TLS 到达时带
  `Strict-Transport-Security: max-age=31536000`；明文响应不带该头。会话 Cookie
  的 `Secure` 也按当前连接是否为 TLS 设置，因此 HTTPS 登录得到 `Secure`、
  `HttpOnly`、`SameSite=Strict`。这不把已经明文发出的密码或 Cookie 变成加密，
  也没有明文到 HTTPS 的自动跳转。
- 管理面仍要求 `X-LC-Request: dashboard` 写请求头、同源 CSP、防帧和
  `no-store`；每个客户端、一次性会话、概述与 `/api/health` 的语义均不变。

## 边界

这是**可选的远程 HTTPS 入口基础**，不是完整远程访问网关。没有自动 ACME/
Let's Encrypt 签发或续期、证书上传页面、通用的证书/私钥生命周期管理或自动
HTTP→HTTPS 跳转、
多管理员/RBAC、源地址允许列表或内建 WAF。`v2.20.0` 的显式客户端 CA 配置
可以在这一 HTTPS listener 上要求可信客户端证书，但不保护继续运行的回环明文
入口或 LC-1 中继，也不认证或授权到具体管理员身份；其严格启动校验、客户端
证书要求及不自动撤销的边界见 [PANEL_MTLS.md](PANEL_MTLS.md)。
`v2.21.0` 的显式轮询只更新上文列出的管理 TLS 快照，不改变中继证书、明文入口
或已建立的连接。未启用轮询时，证书变更仍需要替换文件并重启。HSTS 只作用于浏览器所见的主机，不含
`includeSubDomains` 或 preload；它不能代替正确证书、最小暴露面和访问控制。
没有 QUIC/HTTP3 管理监听，也不提供面板流量与 LC-1 数据面的性能/抗探测结论。

自签证书和直接暴露 TLS 端口只适合受控环境；直接公网 HTTPS 需要自行签发并
保护证书私钥、限制网络入口、保持版本更新，并承担证书与浏览器兼容测试之外的
运维责任。它不会自动改变 rootless/root-assisted 的权限或网络边界。

## 验证口径

Go 回环测试检查默认关闭、默认复用中继证书、独立证书路径、TLS 1.3 与
HTTP/2、TLS 响应 HSTS、明文不发送 HSTS、`Secure` 会话 Cookie 和启动前错误
配置拒绝。真实安装的两档 Chromium 验收各加跑一个独立场景：使用已安装的
`lcd` 同时启动临时中继、回环明文面板与 HTTPS 面板，打开 HTTPS 页面完成首次
管理员设置与刷新，检查协议、HSTS、Cookie 属性和运行条，并确认同进程的明文
健康接口仍可用且无 HSTS。该测试显式接受临时自签证书，只验证浏览器行为和
配置回环，不等价于公网 DNS、可信 CA、真实防火墙、长期值班或对所有浏览器
的兼容认证。基础 HTTPS 的实际提交与流水线见
[RELEASE_v2.19.0.md](RELEASE_v2.19.0.md)；可选 mTLS 的独立回归与边界见
[PANEL_MTLS.md](PANEL_MTLS.md)。`v2.21.0` 另在 Go 测试中以真实 TLS 握手覆盖
轮询、旧/新客户端、错误替换保留旧快照与仅显式 CA 重载；两档 Chromium 安装
验收各跑真实 HTTPS 轮换场景，以原始 TLS 握手核对服务器证书序号、可信客户端
切换和无重启，再以新旧 Chromium 上下文打开页面，详见
[v2.21.0 发布说明](RELEASE_v2.21.0.md)。
