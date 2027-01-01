# lc — LC-1 加密中继与本地 Web 控制台

[![Test](https://github.com/LegspCpd/lc/actions/workflows/test.yml/badge.svg)](https://github.com/LegspCpd/lc/actions/workflows/test.yml)
[![Build](https://github.com/LegspCpd/lc/actions/workflows/build.yml/badge.svg)](https://github.com/LegspCpd/lc/actions/workflows/build.yml)
[![Acceptance and Release](https://github.com/LegspCpd/lc/actions/workflows/acceptance.yml/badge.svg)](https://github.com/LegspCpd/lc/actions/workflows/acceptance.yml)

`lc` 是一个 Go 编写的实验性中继套件：客户端在本地提供 SOCKS5，经由 TLS 1.3
上的 HTTPS/HTTP/2、gRPC 兼容分帧、WebSocket、HTTP/1.1 Upgrade 或
QUIC/UDP 到达中继，再在一条经过双向认证的加密会话里复用多条 TCP 流和 UDP
关联。`v2.3.0` 起外网
传输层使用 uTLS、`golang.org/x/net/http2` 等第三方包；控制台使用内嵌的 React
前端。`v2.4.0` 另提供可选的记录随机加长和静默 cover。这里的“混淆”指这些有限
的传输外形、TLS ClientHello 指纹与记录层整形，不是加密隐藏或不可检测承诺，
细节与限制见 [docs/TRANSPORTS.md](docs/TRANSPORTS.md)。

从 `v2.1.0` 开始，归档同时包含 **`lc`**（客户端、独立中继与配置工具）和
**`lcd`**（内置 Web 控制台的主机守护进程）；`v2.10.0` 起，Linux 归档另带
可选的用户态生命周期管理脚本 `lc-user`，Android 归档仍只有两个二进制。
`lcd` 提供首次启动初始化、登录、可选命名运维账户与只读/管理角色、
概览、客户端创建/停用/轮换/删除、到期与并发会话上限、可选的持久化有效载荷配额、流量与有效载荷计量和
可下载客户端 bundle。它是 **LC-1
实验性控制台**，不是 Xray-core 面板，不能导入或管理 VLESS/VMess/Trojan/
Shadowsocks/REALITY/Hysteria 节点。

`v2.2.0` 增加了面向 systemd 发行版的 `scripts/deploy.sh` 一键部署，以及 LC-1
记录层的原地加解密与发送缓冲复用；线协议仍为 LC-1 v1，与 `v2.1.0` 客户端/中继
保持兼容。这些是记录层的工程实现优化，不代表端到端“百倍性能”或抗审查结论。

`v2.2.1` 补充安装器与 GFW 测量文献调研，并把公开 Release 的 Linux 部署验证
收紧为：标签流水线在发布后下载**该标签的精确版本**，真实安装为 systemd 服务，
核对二进制版本、健康检查、未登录访问边界、最小权限与再次部署不覆盖状态。
运行时功能与线协议没有变化；研究结论见 [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)
与 [docs/RESEARCH.md](docs/RESEARCH.md)。

`v2.3.0` 增加了可热切换的外层载体 `https`（HTTP/2）、`grpc`（HTTP/2 上的 gRPC
风格长度前缀分帧）、`ws`（RFC 6455 二进制帧）和 `httpupgrade`（HTTP/1.1
Upgrade），以及 `golang`、`chrome`、`firefox`、`safari`、`edge`、`ios`
六个 TLS 指纹配置。控制台新增“传输与指纹”面板；旧配置省略
`transport` 时仍按原 HTTPS/HTTP2 与 Go TLS 方式工作。内层仍为 LC-1 v1，四种
载体都不改变其身份校验、加密记录和多路复用。

`v2.4.0` 在记录层加入 `padding_blocks`：每条写出的记录除原有 256 字节分桶外，
随机追加 0..N 个已认证的 256 字节零块（默认 0，最大 64；接近最大记录时自动
截断）。`idle_cover_ms` 可为每个发送方向开启静默掩护：连续无真实写入达到
随机时长后发送一条认证的 `CHAFF`（第 9 型帧），不占信用、不创建代理流，真实
写会推迟发送。两项均可在控制台“传输与指纹”、`PUT /api/transport`、服务端
`server.json` 与下载的 `client.json` 中配置并随重启保留。随机记录加长可与旧
端互通；CHAFF 需要两端 `v2.4.0+`。这些是有界、默认关闭的粗粒度整形，不隐藏
活跃突发的体积/方向/时序，不是恒定速率通道、抗分类保证或新密码套件；剩余
区别见 [docs/PROTOCOL.md](docs/PROTOCOL.md) 与
[docs/RESEARCH.md](docs/RESEARCH.md)。

`v2.5.0` 不改变 LC-1 线协议，重点是交付验证：Test、Build、Acceptance and Release
拆为三条独立工作流。标签构建先产出暂存归档，再在一次性 Ubuntu 24.04 runner
上用**真实 Chromium（Playwright）**对通过安装器部署的默认 systemd 服务完成首次
管理员初始化、创建/暂停/轮换/筛选/删除客户端、校验证书 bundle 的 ZIP 成员、
切换传输参数并验证刷新持久化、复制连接命令、退出与错误密码提示，同时监测页面
异常和意外的 5xx。浏览器验收通过后才发布；随后从公网 Release 再下载、校验并
安装。完整流程与证据边界见 [docs/DEPLOYMENT_SMOKE.md](docs/DEPLOYMENT_SMOKE.md)。
`v2.11.0` 的同一 Chromium 场景还覆盖访问策略表单：无效上限提示、设置并发
上限与未来到期、刷新后保留、轮换后保留、把已启用身份设为已到期及清除限制。
它证明浏览器交互与 API 持久化，不把浏览器当成并发准入或主动撤销的测试器；
这两条数据面路径由 Go 单元/回环测试验证。

`v2.11.0` 还把概览的流量总账、各传输与各客户端计量落实为真实数据面计数。
有效载荷是 SOCKS 会话实际转发的应用字节；开销是成功准入的 LC-1 认证记录字节
减去有效载荷，包含握手、控制、填充与认证标签，但不包含外层 TLS、TCP/UDP、
QUIC 或 gRPC 消息前缀。总量在进程内累计，重启归零，不是账单或流量封顶。
旧版 `rx_bytes`/`tx_bytes` observer 字段保留兼容，新字段与对账规则见
[docs/DASHBOARD.md](docs/DASHBOARD.md#流量与在线统计)。默认安装的 Chromium
验收还会用刚下载的 bundle 启动已安装的 `lc`，经 gRPC 对回环 TCP 回声服务传输
32 KiB，校验 API 的载荷/记录/开销等式与界面刷新后的显示；它不证明其他传输的
真实公网吞吐，也不代替密码学或抗审查审计。

`v2.6.0` 强化管理面凭据存储。新设置的管理员密码以 **Argon2id**
（19 MiB 内存、2 轮、单通道、16 字节随机盐、32 字节输出）计算，`panel.json`
只保存验证器与盐。旧版 PBKDF2-HMAC-SHA256 记录仍可验证；旧管理员成功登录后
会原子升级为 Argon2id，磁盘写入失败则保留原验证器，不阻断登录。此变更不改变
LC-1 线协议，也不把当时默认的回环明文 HTTP 管理面自动变成远程 HTTPS 服务；
远程访问仍可经 SSH 隧道或等价的可信加密通道。`v2.19.0` 起另提供默认关闭的
可选 HTTPS 管理入口，见下文与 [docs/PANEL_HTTPS.md](docs/PANEL_HTTPS.md)。

`v2.7.0` 增加面向 Linux/Android 发布档的 `lc update` 自更新命令：按当前
架构从公开 GitHub Release 下载归档及其 SHA-256 摘要，核对摘要后在安装目录内
暂存、解包并运行候选版本探针，再以保留权限的逐文件重命名替换 `lc`、`lcd`。
替换阶段遇错会从私有备份恢复已替换文件。它不修改配置、身份、证书、管理员
状态或 systemd unit，也不会自动重启服务；自更新不等于供应链签名验证或断电
事务，边界与实测范围见下文。

`v2.8.0` 为 Web 控制台增加**默认关闭**的外发生命周期通知：管理员可在面板保存
一个仅写不可回的 HTTPS Webhook URL，选择启用、停用、替换或移除，并发送测试
事件。客户端创建、实际变更、轮换、删除和传输设置成功更新后，控制面把不含
密钥或流路径的 JSON 事件放入有界队列异步投递；通知失败不阻断管理操作。
出站连接重新解析并只连接公网地址、不继承代理、不跟随重定向，失败按有界退避
重试。它是单接收端、非阻塞、非事务性的运维通知，不是双向聊天机器人或零丢失
事件总线；`v2.31.0` 起可另配**默认关闭**的 HMAC-SHA256 签名，见
[docs/DASHBOARD.md](docs/DASHBOARD.md)。

`v2.34.0` 在生命周期 Webhook 的 Go 调度器上补全队列配置切换与取消：更换目标、
签名密钥或启停状态后，旧代排队、等待重试及在途请求都会被取消并计入 `dropped`，
迟到结果不写入新配置的投递/失败状态；`TryEmit` 为内部调用者分别报告禁用、队列满
和关闭。默认行为、HTTP API 与 UI 不变；入队仍非远端送达，取消不能召回已抵达的
旧请求。

`v2.35.0` 为实验性的原生 QUIC `LC1F` 分片增加默认关闭的发送冗余：
`lc_quic_datagram_fragment_redundancy` 取 `1` 或 `2` 时，每个分片连续发送
额外一或两份相同副本，以容忍部分孤立丢包；默认 `0` 仍每片一份。该选项要求
QUIC 原生数据报及 `128..1200` 字节分片已启用，不作用于未分片消息或可靠 UDP，
没有确认、重传或自适应冗余。接收端增加五秒、最多 256 个消息号的近期完成窗口，
避免副本乱序重排后重复交付或留下多余未完成项；这不是恰好一次保证。计费按实际
发送副本，冗余会增加流量且不能恢复整组副本丢失。字段、资源边界与验证见
[docs/TRANSPORTS.md](docs/TRANSPORTS.md#实验性原生-quic-数据报分片v2300) 与
[v2.35.0 发布说明](docs/RELEASE_v2.35.0.md)。

`v2.36.0` 为上述实验性原生 QUIC 数据报增加默认关闭的固定长度填充：
`lc_quic_datagram_padding: true` 仅在 `quic` 载体、原生数据报及
`134..1200` 字节分片阈值均已启用时有效。发送端把每个未分片 `LC1D` 或
已分片 `LC1F` 封装进带六字节头的 `LC1P`，再以零填充至恰好等于该阈值；
每份冗余副本也各自填充。由于六字节头占用同一额度，开启填充后未分片阈值
是 `F-6`，超过此长度的消息按每片至多 `F-22` 字节的 `LC1F` 载荷拆分。接收端仅在自行启用
填充时接受并剥离 `LC1P`，但启用端仍接受未启用填充的对端发来的普通
`LC1D`/`LC1F`；禁用端丢弃 `LC1P`。计量按实际交出的填充后字节计，填充计入
外层记录与开销而不增加业务有效载荷。它是确定性的自有包格式，不是随机
填充、额外加密或抗流量分析证明，不隐藏外层 QUIC/ACK、可靠流、方向、时序、
包数或分组丢失重传。字段、格式、面板与回退边界见
[docs/TRANSPORTS.md](docs/TRANSPORTS.md#实验性原生-quic-数据报分片v2300) 与
[v2.36.0 发布说明](docs/RELEASE_v2.36.0.md)。

`v2.51.0` 为内嵌面板增加**默认关闭**的实验性每账户管理员登录失败节流。
`-login-throttle-failures`（`LC_LOGIN_THROTTLE_FAILURES`，默认 `0` 关闭，
`1..100` 开启）与 `-login-throttle-seconds`（`LC_LOGIN_THROTTLE_SECONDS`，
默认 `300`，启用时须 `1..86400`）显式开启后，同一账户键连续失败达到阈值的
那次在完成本次口令校验与约 180 ms 延迟后返回
`429 {"error":"too many failed sign-in attempts; try again later"}` 与向上取整
的整数秒 `Retry-After`；随后固定锁定窗口内的 `POST /api/auth/login` 请求
直接返回同样的 `429` 与 `Retry-After`，不运行 Argon2id 或占位 KDF、不等待
约 180 ms、不写会话 Cookie，即使口令正确也拒绝；阈值以内的失败仍是约
180 ms 后的 `401 {"error":"invalid credentials"}`。内置主管理员、命名账户（去首尾空白、
大小写不敏感）、未知但合法的名称以及非法/超长名称共享桶各自计数；锁定期内
的再次尝试不延长原截止时间，完整成功（会话创建与登录结果落盘均成功）后
清除该键计数，凭据正确但会话或落盘失败返回 `500` 不重置。表只在进程内存、
最多 1024 键，空闲满一个锁定窗口即过期，满时先清过期项再淘汰最久未失败的
键；重启清空、不持久化、不按来源 IP 计数，也不防分布式或不同名称的并行
猜测，匿名者可用已知账户名制造最多一个窗口的临时登录拒绝。`429` 尽力记入
`v2.50.0` 登录结果环（`outcome: "failure"`、原状态 `429`），登录页对 `429`
显示独立中英文提示，其余失败文案不变；不新增面板控件、API 或状态字段。
默认关闭时认证、RBAC、会话、客户端、LC-1、传输与配置默认值均不变。细节与
边界见 [管理员登录失败节流](docs/DASHBOARD.md#管理员登录失败节流v2510实验性)、
[RBAC](docs/RBAC.md) 与 [v2.51.0 发布说明](docs/RELEASE_v2.51.0.md)。

`v2.50.1` 是修复发布归档膨胀导致自更新失败的维护补丁。`v2.50.0` 公开的
Linux amd64 归档因打包全部历史发布说明而达到 65 个 tar 成员，超过该版
自更新器的 64 项上限，真实安装验收中的自更新因此报
`release archive has too many entries`。本版把读取上限提高到 512 项，保留
解包总量等原有约束，并新增恰好 512 项可提取、513 项被拒绝的 Linux 单测；
打包脚本仅收录运维手册与当前版本的发布说明，并硬性拒绝超过 64 项的新归档，
让仍运行旧更新器的安装也能升级。它不新增协议、配置字段、面板控件或资产
种类，`v2.50.0` 的标签与公开资产不重写；登录审计的用法与边界仍见
[v2.50.0 发布说明](docs/RELEASE_v2.50.0.md)，修复证据见
[v2.50.1 发布说明](docs/RELEASE_v2.50.1.md)。

`v2.50.0` 为面板管理员登录结果增加独立的实验性有界审计环与只读仪表盘区块：
内置主管理员及命名 `admin`/`viewer` 在 `POST /api/auth/login` 的成功与失败
都会记录 UTC 时间、`success`/`failure`、尝试的规范显示名、命名成功时的
内部 `operator`/`role`、固定方法与路径及原状态码，不含口令、验证器、Cookie、
票证、请求体、来源 IP 或 User-Agent。尝试名去除首尾空白、限制 64 个
Unicode 字符并把控制字符替换为空格，空名显示 `(unnamed account)`；失败行
不给出账户是否存在。环形窗口容量 128、序号单调，与原有 256 条成功变更
审计各自计数和截尾，随 `panel.json` 持久化且兼容旧文件。成功会话若无法
落盘登录结果，服务端立即撤销该会话、返回 `500` 且不写 Cookie；失败路径的
附记尽力而为，不改变原 `401`。`GET /api/auth-audit` 仅主管理员与命名
`admin` 可读，`viewer` 返回 `403`。管理员“操作审计”页新增只读的“管理员
登录结果”区块（累计/保留/容量 128，最新在前），沿用刷新按钮与可见时轮询，
不增加编辑、清空、导出或分页。任何能访问登录入口的调用者都能产生失败
记录并挤出旧条目；该环不是限速、锁定、MFA、入侵检测、告警、防篡改存证或
完整账号历史，也不改变认证、RBAC、客户端、LC-1、配置默认值或数据面。
细节见 [管理员登录结果审计](docs/DASHBOARD.md#管理员登录结果审计v2500实验性)、
[RBAC](docs/RBAC.md) 与 [v2.50.0 发布说明](docs/RELEASE_v2.50.0.md)。

`v2.49.0` 把既有的 `browser` 记录层整形档与参数接入 Web 控制台的“传输与指纹”
卡：管理员可在“流量整形”字段组选择 Legacy 或 Browser 档，并直接编辑随机填充、
空闲覆盖、发送前抖动、空闲掩护突发与开场 CHAFF 记录数。选择 Browser 时，界面
会把零值预览为后端将采用的默认值（12 块 / 1800 ms / 4 ms / 3 帧 / 3 帧）并保留
已填的非零值；Browser 档中把单个参数填 0 不会单独关闭该项，而是明确报错要求
改用非零值或切回 Legacy。切回 Legacy 会把三个仅 Browser 的字段禁用并归零，
可继续显式设置 0 关闭随机填充或静默覆盖。保存沿用受保护的 `PUT /api/transport`、
`server.json` 持久化、现有热更新与客户端 bundle，不改线协议、配置字段名、默认
值或旧客户端兼容边界，且只对之后建立的新会话生效。它只是既有启发式参数的面板
编辑入口，不是新整形算法、真实浏览器流量拟合或抗流量分析证明。行为与边界见
[docs/TRANSPORTS.md](docs/TRANSPORTS.md#31-当前-main浏览器启发式档与兼容)、
[docs/DASHBOARD.md](docs/DASHBOARD.md) 与
[v2.49.0 发布说明](docs/RELEASE_v2.49.0.md)。

`v2.48.0` 让离线诊断 `lc traffic-report` 与 `lc traffic-compare` 的文件输入
透明读取 gzip 压缩的 classic pcap 或 pcapng（例如 `.pcap.gz`、`.pcapng.gz`），
不依赖扩展名：文件开头为 gzip magic `1f 8b` 时先流式解压，再交给原有格式
解析器；非压缩文件保持原路径。gzip 头部元数据不进入输出，串联 member 视为
同一条解压字节流；校验损坏、截断、尾随垃圾、空或非捕获载荷、解压字节超过
4 GiB 固定安全预算均非零报错，不输出部分报告。两个命令的每一侧可独立为
raw 或 gzip，`lc-traffic-report/v1` / `lc-traffic-compare/v1` schema、统计
口径、记录/流限额与全部协议、配置、面板、bundle 默认值不变；仍只读、不
联网，不新增抓包或抗探测证明。用法与边界见
[docs/TRAFFIC_REPORT.md](docs/TRAFFIC_REPORT.md#gzip-压缩输入v2480实验性) 与
[v2.48.0 发布说明](docs/RELEASE_v2.48.0.md)。

此前的 `v2.47.0` 为离线诊断 `lc traffic-report` 与 `lc traffic-compare` 增加实验性
pcapng 只读输入支持，同时保留原 classic pcap 路径、JSON schema
（`lc-traffic-report/v1`、`lc-traffic-compare/v1`）与统计口径。解析器按文件
起始 magic 识别格式，不依赖扩展名；pcapng 支持 Section Header Block、
Interface Description Block、Enhanced Packet Block 与已废弃的 Packet Block，
按 section 声明的字节序、接口 link type 及 `if_tsresol` / `if_tsoffset` 换算
Unix 纳秒时间戳（缺省微秒，细于纳秒向零截断）。每个 section 可声明多个
接口，每个包按所属接口的链路类型解析；未知块按长度整体跳过，不带时间戳的 Simple Packet Block
明确拒绝。块长须为 4 的倍数、12 字节至 16 MiB 且头尾一致；不支持的格式或
主版本、未知接口、选项长度错误、溢出或负时间戳、截断、超限额均报错且不
输出部分报告。`capture.link_type` 只回显首个接口类型，跨接口或跨 section
不校准时钟、不拆分统计；仍不抓包、不解密、不执行内容、不联网，也未做真实
浏览器或受限网络抓包拟合。字段、格式、示例与边界见
[docs/TRAFFIC_REPORT.md](docs/TRAFFIC_REPORT.md#pcapng-输入v2470实验性) 与
[v2.47.0 发布说明](docs/RELEASE_v2.47.0.md)。

`v2.46.0` 为 `v2.45.0` 的单擦除异或校验 `lc_quic_datagram_fec` 增加 Web 控制台
控件与 bundle 下发：在 QUIC 原生数据报分片阈值下新增默认未勾选的“单擦除
异或校验帧 · 实验性”复选框，仅在原生数据报启用且分片阈值非零时可用；阈值
改为 `0`、关闭原生数据报或切换非 QUIC 载体时清除该草稿，恢复合法阈值不会
自动恢复旧选择。保存沿用受保护的 `PUT /api/transport`、`panel.json`、
`server.json` 与客户端 bundle，不新增端点、文件或线格式；会话建立时固定
快照，修改后须新建连接或重新下载 bundle。该字段依赖 `quic` 载体、原生
数据报与非零分片，不需要 `134` 字节填充下限，也不要求同时启用填充、冗余
或发送前延迟；旧版严格配置解析仍会拒绝未知字段，回退前须关闭并协调重启。
它仍是单擦除实验帧，不提供通用纠删码、确认、重传或性能保证，详见
[docs/TRANSPORTS.md](docs/TRANSPORTS.md#实验性原生-quic-数据报分片v2300) 与
[v2.46.0 发布说明](docs/RELEASE_v2.46.0.md)。

`v2.45.0` 为实验性原生 QUIC 数据报分片增加默认关闭的单擦除异或校验：
`transport.lc_quic_datagram_fec: true` 仅在 `quic` 载体、原生数据报及非零
`lc_quic_datagram_fragment_size` 均已启用时有效。发送端为每条已分片消息在
各数据片及其冗余副本之后发送一次 `LC1E`；它携带消息号、片数、末片真实
载荷长度和按最大片载荷零补齐后的全部 `LC1F` 载荷异或值。自行启用的接收端
在现有五秒、32 条未完成消息的有界窗口内，若已收到校验帧及其余全部数据片，
可重建恰好一个缺失片，再交回原有 `LC1F` 重组与 `LC1D` 校验。未分片小消息
不产生校验帧；校验帧丢失、同时缺两片或超时仍不能恢复。它不确认、不重传、
不改变拥塞控制，也不保证到达、降低时延或抵抗流量分析。额外校验帧按实际
线上字节计入记录发送量、接收量及开销；配置、帧格式、兼容与回退边界见
[docs/TRANSPORTS.md](docs/TRANSPORTS.md#实验性原生-quic-数据报分片v2300) 与
[v2.45.0 发布说明](docs/RELEASE_v2.45.0.md)。该版没有新增面板控件；`v2.46.0`
起已接入面板复选框与 bundle 下发，见上文。

`v2.44.0` 在 `v2.43.0` 内层混合握手之上增加默认关闭的实验性
**独立 ML-DSA-65 身份认证**。服务端手工配置 `lc_mldsa_identity_file` 和
`lc_mldsa_clients`，客户端成对配置 `lc_mldsa_private_key_file` 与
`lc_server_mldsa_public_key`，并且双方仍须显式开启
`transport.lc_inner_hybrid_pq`。配置齐全时，新会话使用自有 `LCMH` v3/套件 3
握手：保留 Ed25519，同时以独立的 ML-DSA-65 私钥签名并验证对端固定公钥；
`LCMF` Finished 区分确认角色后再进入原 AES-256-GCM 记录层。新身份不由
Ed25519 密钥派生，`lc mldsa-keygen -out NEW_FILE` 仅在独占新建的 `0600`
文件中写入随机 seed，并在标准输出打印公钥。它是手工配置的实验增量，
管理面板不生成或轮换这些密钥，下载的 bundle 也不包含它们；已有面板
客户端、自动轮换、旧端严格配置与默认经典/`LCQH` 路径不因此改变。这是
自定义握手的工程实现，不是标准化协议、完整后量子迁移、独立审计或
抗探测证明，详见
[docs/PROTOCOL.md](docs/PROTOCOL.md#34-可选独立-ml-dsa-65-身份认证v2440实验性)、
[docs/TRANSPORTS.md](docs/TRANSPORTS.md#23-独立-ml-dsa-65-内层身份v2440实验性)
与 [v2.44.0 发布说明](docs/RELEASE_v2.44.0.md)。

`v2.43.0` 为内层 LC-1 握手增加默认关闭的实验性布尔字段
`lc_inner_hybrid_pq`。两端都设为 `true` 时，新会话使用临时的
X25519 与 ML-KEM-768 混合密钥封装，保留 Ed25519 双向身份认证，并从
两个共享秘密派生 AES-256-GCM 记录密钥；认证签名、证书与经典记录格式
并未全部替换为后量子算法。它与外层 `lc_tls_hybrid_pq` 相互独立，可用于
五种载体和包括浏览器 uTLS 在内的所有指纹档。没有试跑经典握手或自动回退：
配置不一致的新连接会失败。面板应用只影响之后的新内层握手，不关闭已有会话；
客户端须重新下载 bundle 并重启，两端都更新后才会采用新握手。省略或
`false` 保留经典 LC-1；旧端会拒绝含未知字段的严格配置，降级前须移除字段。
这不是 ML-DSA 身份签名、后量子证书、完整后量子安全或独立审计结论，详见
[docs/PROTOCOL.md](docs/PROTOCOL.md#33-可选内层混合后量子握手v2430实验性)、
[docs/TRANSPORTS.md](docs/TRANSPORTS.md#22-lc-1-内层混合后量子握手v2430实验性)
与 [v2.43.0 发布说明](docs/RELEASE_v2.43.0.md)。

`v2.42.0` 为 `transport` 增加默认关闭的实验性布尔字段
`lc_tls_hybrid_pq`。设为 `true` 时只允许搭配 `fingerprint: "golang"`，
并在标准 Go TLS 栈上强制新握手使用 TLS 1.3、仅允许
`X25519MLKEM768`（X25519 与 ML-KEM-768 的混合密钥交换）且禁用会话票据。
该策略适用于 `https`、`grpc`、`ws`、`httpupgrade` 与 `quic` 五种载体的
外层 Go TLS；`quic` 只支持 Go 指纹，仍使用自己的 ALPN。推荐客户端与
服务端都升级到 `v2.42.0` 并显式设 `true`，同时保持原有模式、路径、证书、
CA 与 LC 身份一致；lc 不增加能力协商或经典密钥交换自动回退。设置只约束
新建 TLS 握手（包括 QUIC 握手）：服务端面板保存后对新握手生效，已有连接
不会因此被主动断开；客户端仍须下载新 bundle（或手工改配置）并重启。
省略或设为 `false` 在本版语义相同，均保留原行为；旧端会拒绝带未知字段的
严格配置，降级前须从配置中移除该字段。该字段不是完整后量子方案：证书签名
与认证仍为经典算法；当时 LC-1 内层握手仍是
X25519+Ed25519（`v2.43.0` 起可另行选择混合后量子内层握手），
尚未实现 ML-DSA-65、后量子证书认证或完整后量子套件；也不
等同于 ECH、REALITY 或新的 LC 线协议。字段、面板、错误模式和验证边界见
[docs/TRANSPORTS.md](docs/TRANSPORTS.md#21-外层-tls-混合后量子密钥交换v2420实验性)
与 [docs/RELEASE_v2.42.0.md](docs/RELEASE_v2.42.0.md)。

`v2.41.0` 为独立客户端增加默认关闭的实验性 SOCKS5 UDP 直连允许表
`lc_direct_udp_targets`，与 `v2.40.0` 的 TCP 表 `lc_direct_targets` 独立。
UDP 关联先向本机 SOCKS 客户端应答，再按每条合法数据报查询同一套目标规则；
命中的目标使用自己的本地 UDP 套接字，不经 LC 会话、原生 QUIC 分片/填充、
中继加密、配额、限速或流量统计，单关联最多 64 个成功直连目标。未命中仍
惰性使用原中继路径；失败只丢包、不回退；已打开的中继流出错会终止整份
关联。它暴露本机出口及本地 DNS，不是 TUN、全局分流、可靠 UDP 或加密
直连；省略字段保持旧行为，旧版二进制会拒绝未知字段。语法、逐包语义与
验证边界见 [docs/DIRECT_RULES.md](docs/DIRECT_RULES.md)。

`v2.40.0` 为独立客户端增加默认关闭的实验性本地 TCP 直连允许表
`lc_direct_targets`。显式匹配的 SOCKS5 CONNECT 由本机直连，不经 LC 中继，
因此不消耗中继配额或计入流量统计，也失去中继对这条连接的加密、隐藏来源
地址、访问控制与可用性保护；直连会向目标及本地 DNS 暴露本机出口，失败不
回退中继。规则只认已经提交的域名、字面 IP/CIDR 与端口，不做 DNS 解析匹配、
不处理 UDP，不是 TUN 或全局分流。`lc fleet` 仍在读取目标前选择并探测节点；
默认配置、服务端、线协议、链接与面板不变。语法、安全边界与兼容性见
[docs/DIRECT_RULES.md](docs/DIRECT_RULES.md)。

`v2.39.0` 为 lc 私有订阅包增加实验性的显式前台刷新命令
`lc subscription follow -url HTTPS_URL -dir MANAGED_DIR [-listen ...] [-ca FILE]
[-bearer-file FILE] [-timeout 30s] [-interval 5m]`。它只在**自己首次创建的
受管目录**上工作；手工导入目录、无标记或标记损坏的目录一律拒绝。首次立即
拉取，此后在上一次拉取和落盘都结束后等待 `-interval`（默认 `5m`，CLI 允许
`30s..24h`）；失败向 stderr 报告后继续重试，不缓存、不协商版本、不做条件
请求或指数退避。只有完整包通过原 HTTPS 与链接校验才进入更新；原始字节
SHA-256 和 listen 都未变时不写盘，变更时在兄弟暂存目录物化整份新 fleet，
再以两次目录重命名替换，失败保留最后成功版本。它不热加载运行中的 `lc fleet`，
不把旧节点停用/撤销，也不是后台服务、系统守护进程或第三方订阅协议；两次
重命名间目标短暂缺席、掉电恢复、残留私钥和覆盖语义见
[docs/SUBSCRIPTIONS.md](docs/SUBSCRIPTIONS.md#实验性受管定时刷新v2390)。

`v2.38.0` 为 `lc probe` 增加默认关闭、仅显式启用的排序候选导出：
`-rank -save-ranked NEW_FILE`（不能再指定 `-node`）先按原规则探测全部启用
节点并写出报告；只有全部成功才把排序后的启用节点排在新候选前面，原样保留
禁用节点在末尾及其余 fleet 字段，排他创建 `0600` 新文件。它不覆盖源
`fleet.json`、不热加载运行中的 fleet、不改策略、SOCKS 凭据、子配置或服务端；
候选仍是实验性人工审阅材料，`round-robin` 不会变为 `priority`，之后须由
操作者另行启动，且可能含本地明文凭据。用法、路径转换及失败边界见
[docs/PROBE.md](docs/PROBE.md#导出排序后的候选配置v2380实验性)。

`v2.37.0` 为上述实验性原生 QUIC 数据报增加默认关闭的发送前随机延迟：
`lc_quic_datagram_jitter_ms` 取整数 `0..500`，`0` 保持旧行为；非零须为
`quic` 载体且启用 `lc_quic_datagrams`，不要求启用分片、冗余或填充。
发送端对每条出站原生消息抽取一次系统 CSPRNG 纳秒级延迟，范围从 `0` 到
所设毫秒数（含端点），等待后再发。同一条消息的所有分片和冗余副本共享
这一次延迟，后续消息独立抽取；系统 CSPRNG 读取失败时既有辅助函数返回
零延迟而不报错。它是发送端本地时序整形，不协商、不改帧
格式、不要求接收端设置，也不改变计量；可能增加延迟，不控制 QUIC 握手、
确认或拥塞控制，不隐藏外层包长、数量、方向、时序或可靠流，不是吞吐、
抗丢包或抗流量分析保证。字段、取消语义、面板与回退边界见
[docs/TRANSPORTS.md](docs/TRANSPORTS.md#实验性原生-quic-数据报分片v2300) 与
[v2.37.0 发布说明](docs/RELEASE_v2.37.0.md)。

`v2.9.0` 增加第五种外层载体 `quic`：中继在同一个公开监听端口上同时接收 TCP/TLS
与 UDP，QUIC 使用 TLS 1.3 和专用 ALPN `lc-quic-v1`，每条连接的一条双向流承载
一条 LC-1 会话。它使用 Go `crypto/tls`，因此浏览器 uTLS 指纹档只适用于此前的
TCP 载体；没有 0-RTT、HTTP/3 伪装；`v2.9.0` 当时也没有原生 Salamander。
`v2.29.0` 的实验包层选项见下文（`v2.13.0` 自有 AEAD 档仍保留）。`v2.9.0` 初始的 SOCKS5 UDP 关联由 LC-1 封装在
QUIC 可靠流内；`v2.25.0` 起可两端显式开启 RFC 9221 原生 QUIC 数据报，让该 UDP
关联不做重传，但不会因此获得 Hysteria2 的原生调度、拥塞调优或丢包容忍性能
保证。所有载体
的会话计数和观察者统计现在只在内层客户端身份认证成功后开始；细节与部署要求见
[docs/TRANSPORTS.md](docs/TRANSPORTS.md)。

`v2.10.0` 把主机部署明确拆为两个档位。**root-assisted** 仍由 `deploy.sh`
以管理员权限安装系统单元、创建专用服务账户并仅授予绑定低端口的能力；**rootless**
由普通登录用户运行 `deploy-rootless.sh`，不需要 sudo，不写系统目录、不创建服务
账户、不申请 capabilities，默认用 `8443/tcp+udp` 和回环 `2096/tcp`。两者运行同一套
LC-1 `lc`/`lcd`，管理面均默认明文回环 HTTP，rootless 不是匿名或隔离容器保证。
首次引导值之外的面板配置、加密、备份与清理边界见下文“无 Root 用户态部署”。

`v2.11.0` 的面板还为每个客户端提供可选的**到期时间与并发会话上限**。
`max_devices` 沿用了接口字段名，实际按已认证的 LC-1 会话计数（`0` 不限，
最大 `64`），不是物理设备数或硬件指纹。到期及降低上限会主动撤销已准入的到期
或超额会话；延期、清除期限或提高上限不会重建已经撤销的会话，仍存活的会话按
新期限重排撤销时刻。普通停用、轮换与删除仍只阻止新会话，不主动断开原有长连接。
策略随 `panel.json` 持久化，只由 `lcd` 面板管理的接入执行；独立 `lc server`
不读取它，客户端 bundle 和线协议也不变。语义与边界见
[docs/DASHBOARD.md](docs/DASHBOARD.md#到期与并发会话上限)。

`v2.12.0` 为每个客户端增加可选的**有效载荷配额**（`traffic_quota_bytes`，
`0` 不限）。配额只累计成功转发给代理目标的上下行应用字节，不把握手、填充、
认证标签或外层封装算作用量；达到额度后撤销该身份的已准入会话并拒绝新会话。
额度与成功落盘的累计值保存在 `panel.json`，重启后恢复；达到额度、跨越检查点
或最后一个会话排空后尝试原子保存绝对计数。它是**软预算**：最后在途的读块或
数据报允许完成，未成功落盘的增量在崩溃或强杀时可能遗漏，不是硬性字节封顶、
计费账单或预付套餐凭证。管理员可以提高额度或清除用量，但不会复活已撤销的
会话；在线或尚在排空时禁止重置。配额与下文的内存生命周期遥测是两套计数，
重置或重启不会抹掉后者，轮换保留最后成功落盘的配额基线而不迁移旧身份的
实时计数。语义、接口与限制见
[docs/DASHBOARD.md](docs/DASHBOARD.md#有效载荷配额v2120)。

**`v2.22.0` 的实验增量**是在 `v2.17.0` 的 lc 私有订阅包上增加显式一次性
HTTPS 拉取：`lc subscription fetch -url HTTPS_URL -dir NEW_DIR [-listen ...]
[-ca FILE] [-bearer-file FILE] [-timeout 30s]`。响应先在内存中限长、校验为
完整包，再交给原导入器原子写入全新目录；输出不打印包内容。可选用一个私有
CA 替代系统根，并从文件读取固定 Bearer；不跟随重定向、不读取代理环境、
不支持压缩响应；`v2.22.0` 的 `fetch` 自身没有自动刷新、版本协商、证书固定/
CRL/OCSP、令牌生命周期或对已导入目录的更新（`v2.39.0` 另有实验性显式
`follow` 前台命令，不是常驻服务）。`-url` 和命令行进程信息仍可能暴露秘密；它只是手工
拉取 lc 自己的私钥包，不是通用第三方订阅或匿名传输。边界与实测见
[docs/SUBSCRIPTIONS.md](docs/SUBSCRIPTIONS.md#一次性-https-拉取v2220) 和
[v2.22.0 发布说明](docs/RELEASE_v2.22.0.md)。

**`v2.23.0` 的实验增量**是 `lc client` 与 `lc fleet` 的可选本地 SOCKS5
用户名/密码认证（RFC 1929）：两份配置可分别设置 `lc_socks_username` 和
`lc_socks_password`，两者必须同时非空且各不超过 255 个 UTF-8 字节。省略时
仍是默认无认证的 CONNECT/UDP ASSOCIATE；配置后本地握手必须先通过认证，
`fleet` 在轮转/探测节点前只认证一次，子配置中的该凭据对被 fleet 管理的入口
无效。它不改 LC-1 线协议、服务器身份或外网 TLS；RFC 1929 在本地 SOCKS TCP
上明文传送口令，UDP 数据报不逐包认证，不是本机多用户隔离或加密访问网关。
仍须使用回环监听或受保护的本机通道，细节与部署示例见
[本地 SOCKS5 认证](docs/LOCAL_SOCKS5_AUTH.md)和
[v2.23.0 发布说明](docs/RELEASE_v2.23.0.md)。此前版本的实现与验证说明保留
在各自的发布文档中。

**`v2.24.0` 的面板增量**是默认保留内置主管理员、同时可选创建命名运维账户，
由服务端区分完整控制权限 `admin` 与只读 `viewer`。每位成员拥有独立名称和
Argon2id 密码验证器，持久化到原 `panel.json`；修改名称、角色、密码、启用
状态或删除会撤销该账户的全部现有会话，重新启用需要重新登录。`viewer` 只可
读取概览与客户端清单：概览中的地址、流路径、服务器公钥、证书指纹、完整
传输配置和 QUIC 包口令由中继服务端脱敏；通知、bundle、全部写操作及账户管理
均返回 `403`，不依赖隐藏前端按钮。内置主管理员的登录请求与既有安装保持
兼容，命名账户不能使用主管理员口令。权限只作用于管理面板，不改变客户端、
线协议、中继准入或 mTLS 证书门禁，不是 OIDC、通用强制 MFA 或持久化会话
（`v2.52.0` 仅为命名账户提供默认关闭的可选 TOTP，见下文）；该版不含
管理操作审计，另行可选的元数据日志见下文 `v2.26.0`。
角色矩阵、API、验证范围与限制见 [docs/RBAC.md](docs/RBAC.md) 和
[v2.24.0 发布说明](docs/RELEASE_v2.24.0.md)。此前版本的实现与验证说明保留
在各自的发布文档中。

**`v2.25.0` 的实验增量**是 `quic` 载体上默认关闭的 SOCKS5 UDP 原生数据报：
`transport.lc_quic_datagrams: true` 在服务端与客户端同时启用后，UDP 关联用
同一经过认证的 QUIC 连接上的 RFC 9221 不可靠数据报传输，不再作为 LC-1 记录
经可靠流重传。可靠流继续承载 LC-1 控制、TCP 及其它流量；UDP 载荷受路径允许
大小约束，超限或丢失只丢弃而不分片重传。同版服务端未启用时只拒绝该原生
关联，不静默降级；旧服务端不保证能协商这个新帧，因此请两端显式升级并开启
或都保持关闭。默认配置与旧客户端路径保持不变。它只覆盖 lc 内置 SOCKS5
UDP，不是 Hysteria/其它 QUIC 客户端兼容层，也未为本机 TUN、第三方客户端、
性能或抗探测性提供新保证。字段、帧格式、计量、切换与验证边界见
[docs/TRANSPORTS.md](docs/TRANSPORTS.md#实验性可选的原生quic数据报v2250)和
[v2.25.0 发布说明](docs/RELEASE_v2.25.0.md)。

**`v2.26.0` 的实验增量**是管理面的**有界操作审计**：成功的客户端、传输、
通知和命名运维账户变更在返回 `2xx` 前写入 `panel.json`，记录 UTC 时间、
操作者名称/ID/角色、固定动作名、方法、路径及状态码。仅内置主管理员和命名
`admin` 可读取最新在前的事件；`viewer` 返回 `403`。审计只保留最近 256 条，
序列号单调递增，重载保留；不记录请求体、口令、密钥、bundle 或查询串，也不
记录登录/登出、被拒绝或校验失败的请求（`v2.50.0` 起的管理员登录结果另见
上文独立审计环）。业务变更与审计分别落盘，审计保存
失败可能返回 `500` 而业务已生效；日志不是防篡改账本、外部集中审计、事务
回滚或实时告警，无清空/导出接口。旧功能默认保持、旧客户端与 LC-1 线协议、
中继及浏览器界面不变。细节见
[管理操作审计](docs/DASHBOARD.md#管理操作审计v2260实验性)和
[v2.26.0 发布说明](docs/RELEASE_v2.26.0.md)。

**`v2.27.0` 的面板增量**是给上述有界审计增加只读的管理员视图：内置主管理员
与命名 `admin` 可从导航进入“操作审计”（Audit trail），查看累计记录数、
当前保留数与容量，以及最新在前的序号、浏览器本地时间、操作者与角色、动作和
原请求方法/状态/路径。页面进入时读取 `GET /api/audit`，可见时每 15 秒自动
刷新，也可手动刷新；`viewer` 没有入口且直连仍为 `403`。界面只显示服务端
已有的事件，不新增后端字段、记录范围或写/清空/导出接口，不改认证、RBAC、
客户端、LC-1、传输或默认配置。自动刷新不是实时告警，界面不是防篡改存证；
名称和路径按文本呈现，路径仍可能含标识且不应写入秘密。细节见
[只读审计视图](docs/DASHBOARD.md#只读审计视图v2270实验性)和
[v2.27.0 发布说明](docs/RELEASE_v2.27.0.md)。

**`v2.33.0` 的实验增量**是给 `lc probe` 增加默认关闭的 `-rank` 手工排序
辅助。单轮按 `latency_ms`、多轮按 `rtt_median_ms` 将成功节点从低到高排列，
失败节点统一置后；同分及失败节点保留原配置中的相对顺序。它只重排本次
诊断报告，显式指定时 JSON 顶层才增加 `ranked_by`，不写回 `fleet.json`，
不改变运行中 fleet 的优先级、冷却、轮转或已有连接。`v2.38.0` 允许在同一
显式排序且全部成功时另存新候选文件，仍不改源配置或运行实例；导出边界见
[docs/PROBE.md](docs/PROBE.md#导出排序后的候选配置v2380实验性)。排序不是自动选路、
吞吐测速、丢包测量或长期服务质量结论；口径与示例见
[docs/PROBE.md](docs/PROBE.md)，发布证据见
[v2.33.0 发布说明](docs/RELEASE_v2.33.0.md)。

**`v2.32.0` 的实验增量**是给 `lc probe` 增加可选的认证控制面延迟采样。
`-samples N` 默认 `1`、允许 `1..10`；多轮时在同一条新取得且已准入的临时
LC-1 会话上顺序发新的随机 `PING`，逐轮等待并核对加密 `PONG`，另报向上取整
的每轮 `rtt_ms` 及最小、中位、最大毫秒数。`latency_ms` 仍是外层建立、双向
认证到首个回复的总耗时，不是纯网络 RTT；多轮也不重复握手、不测量吞吐、丢包
或数据面健康，不自动改动 fleet 冷却、优先级或路由。默认单轮报告保持原形状，
多轮只在 `lc.probe.v1` 追加可选字段，协议和服务端应答不变；失败节点不输出
部分样本。计时口径、统计规则、兼容性与回环验证见
[docs/PROBE.md](docs/PROBE.md)，发布证据见
[v2.32.0 发布说明](docs/RELEASE_v2.32.0.md)。

**`v2.29.0` 的实验增量**是在既有可选 QUIC 包信封中增加
`lc_quic_packet_obfuscation: "salamander-native"`。它不新增传输、端口或
ALPN，只对 `quic` 外层交给 UDP 套接字的整份数据报做上游 Salamander 同格式的
掩码：每包以系统 CSPRNG 生成 8 字节盐并置于线上，用
`BLAKE2b-256(PSK || salt)` 循环 XOR 后续负载，固定开销 8 字节，没有认证标签
或填充。PSK 在首尾去空白后为 4–1024 个 UTF-8 字节；该档有意不认证，错误
密钥或损坏数据由后续 QUIC TLS 拒绝，不能把包层本身当作额外身份认证、独立
防重放或抗流量分析证明。默认 `none` 与 `v2.13.0` 的 legacy `salamander`
AEAD 档不变。线上构造与 [apernet/hysteria](https://github.com/apernet/hysteria/blob/8dcf134363dfbb333ad7c312a745d463aa8f5218/extras/obfs/salamander.go)
的该文件一致，并做独立金标准向量检查；但 ALPN、TLS 认证、会话与流量调度仍为
lc 自己的协议，**不是完整 Hysteria2 兼容实现，也未做原生对端端到端互通测试**。
配置、兼容语义、控制台操作与人工核验边界见
[docs/TRANSPORTS.md](docs/TRANSPORTS.md#实验性可选的-quic-包信封v2130) 与
[v2.29.0 发布说明](docs/RELEASE_v2.29.0.md)。

**`v2.31.0` 的实验增量**是外发生命周期 Webhook 的可选请求签名。默认不配置
密钥，线上请求与旧版相同；管理员可保存一个只写不可回的 32–256 字节密钥，
之后每次投递尝试携带 UTC Unix 秒的 `X-LC-Timestamp` 和
`X-LC-Signature: v1=<hex>`。签名是
`HMAC-SHA256(key, timestamp + "." + 原始 JSON 请求体)`；重试使用同一事件体。
面板可写入、替换或单独移除密钥，状态只报告是否配置；校验拒绝控制字符且不回显
密钥。它提供接收端可选的来源完整性检查，不防重放、没有密钥发现或第三方
Webhook 兼容声明，不改变通知元数据、HTTPS 出站边界、尽力投递语义或其他协议。
[docs/DASHBOARD.md](docs/DASHBOARD.md#生命周期-webhookv280v2310-可选-hmac-sha256-签名)
给出 API、摘要算法、轮换/清除与限制；[v2.31.0 发布说明](docs/RELEASE_v2.31.0.md)
记录托管验收边界。

**`v2.30.0` 的实验增量**是原生 QUIC 数据报之上的可选应用层分片与重组：
`transport.lc_quic_datagram_fragment_size` 默认 `0`（关闭）；设置为
`128..1200` 字节且两端均启用 `lc_quic_datagrams: true` 后，超过该线上限的
`LC1D` 数据报在发送端拆为 `LC1F` 分片，每片仍是独立的 RFC 9221 不可靠
数据报，带 16 字节头（magic、消息号、索引、分片数），在接收端按会话有界
重组后再走原有 `LC1D` 解复用。它旨在为受限 QUIC 数据报额度的路径试验较大的
UDP 业务报文，不重传、不确认、不保证整条消息到达，也没有跨消息调度、拥塞
算法或抗探测证明；默认每片一份，任一片丢失即无法完成整条消息。`v2.35.0`
另可让发送端为每片附加一或两份冗余副本，仍不保证送达。`v2.36.0` 可在两端
自行启用后使用确定性的固定长度 `LC1P` 填充，减少本端原生数据报的长度差异，
不改变外层 QUIC 可观测性或投递保证。`v2.37.0` 可另设发送端本地的每条
原生消息发送前随机延迟，不增加帧或改变对端行为。该分帧是 lc 自有格式，
不是 Gecko 线兼容，不将原生 QUIC 数据报称为已实现完整 LC-UDP/Hysteria2 或
Brutal。默认配置、未启用时的线上字节、可靠 UDP、其它载体、TCP 和 LC-1
记录保持不变。字段、面板行为、计量与边界见
[docs/TRANSPORTS.md](docs/TRANSPORTS.md#实验性原生-quic-数据报分片v2300) 与
[v2.30.0 发布说明](docs/RELEASE_v2.30.0.md)。

**`v2.28.0` 的实验增量**是离线诊断命令
`lc traffic-compare -baseline FILE -candidate FILE [-json] [-max-packets N] [-max-flows N]`。
它沿用 `traffic-report` 的只读捕获解析与限额（`v2.47.0` 起两者均接受
classic pcap 与 pcapng，`v2.48.0` 起文件输入还可为 gzip 压缩），分别统计两份捕获的
原始线上包长、有效载荷包长与单向流内到达间隔；长度低于 2048 的样本精确
分桶，更大的值按二次幂区间量化，再输出三个可解释的总体变差距离及两侧样本
数。它只给出无阈值、无显著性的描述量，不做逐包配对、不生成流量、不自动
调参，也不证明抗探测、分类不可区分或真实浏览器拟合。JSON 使用独立 schema
`lc-traffic-compare/v1`，不改变 `traffic-report` 的 schema、LC-1、传输、
配置或默认行为。分桶公式、缺样本语义、示例与适用范围见
[docs/TRAFFIC_REPORT.md](docs/TRAFFIC_REPORT.md#离线比较lc-traffic-comparev2280实验性)。

**`v2.21.0` 的实验增量**是在可选 HTTPS 管理入口上增加默认关闭的**显式证书/
客户端 CA 轮询热重载**：`-panel-tls-reload-seconds` /
`LC_PANEL_TLS_RELOAD_SECONDS` 为 `1..86400` 时，`lcd` 按该秒数间隔重新读取
显式配置的独立面板证书/私钥和/或显式客户端 CA。默认 `0` 不轮询。启用轮询至少
要有其中一项显式材料；只复用中继证书时不会轮换中继证书，显式 CA 单独存在时
只重载该 CA。每轮先读取和校验本轮启用的全部材料，成功才用一个不可变候选配置
替换后续新握手所用快照；任一项读取或校验失败都保留旧快照、记录错误并重试。
它不是文件系统事务：新证书和旧 CA 若各自仍合法，轮询可能短暂接受这种跨代
组合，随后再收敛。已有 TLS 连接不会被强制关闭，撤销 CA 只影响之后的握手；
不提供签发/续期、CRL/OCSP、按叶子实时撤销、管理页或 ACK 确认。配置、状态边界
与真实验收见 [docs/PANEL_HTTPS.md](docs/PANEL_HTTPS.md) 和
[v2.21.0 发布说明](docs/RELEASE_v2.21.0.md)。

**`v2.20.0` 的实验增量**是在可选 HTTPS 管理入口上增加默认关闭的客户端证书
mTLS：`-panel-tls-client-ca` / `LC_PANEL_TLS_CLIENT_CA` 指向显式受控的 CA
PEM 信任包后，HTTPS 握手必须持有由该包验证、用途为客户端认证的有效证书；
不需要客户端私钥，也不合并系统公共根。它不保护继续运行的回环明文入口或
LC-1 中继，不提供自动登录、管理员身份映射/RBAC、CRL/OCSP 或自动轮换，也不
改变旧配置与客户端 bundle；该版证书/CA 只在启动时读取，`v2.21.0` 可在显式
配置上按秒轮询，其他边界不变。配置、OpenSSL 测试证书示例和验证边界见
[docs/PANEL_MTLS.md](docs/PANEL_MTLS.md)。

**`v2.19.0` 的实验增量**是默认关闭、按需启用的 HTTPS 管理面板入口：
`lcd` 可在同一进程同时保留回环明文监听并增加一个 TLS 1.3 HTTPS listener，
共用路由、API 与管理员会话，不改 LC-1 协议或客户端 bundle。只指定监听时
复用中继证书，也可通过独立证书/私钥配置；TLS 响应带 HSTS、会话 Cookie 为
`Secure`，明文响应不伪装。该版自身不要求客户端证书；`v2.20.0` 在其上增加
可选的 mTLS，`v2.21.0` 可进一步轮询显式管理证书/CA，但仍没有自动签发/续期
证书、HTTP 跳转或多管理员，也不会自动
修改防火墙。基础配置、启动失败条件与验证边界见
[docs/PANEL_HTTPS.md](docs/PANEL_HTTPS.md)。

**`v2.19.1` 的维护补丁**修正握手 socket 期限先于 Go context 定时器回调触发的
窄竞态：调用方自己的截止已经到达时，底层 `net.Error.Timeout()` 现在统一返回
`context.DeadlineExceeded`，仍保留客户端关闭和更早的独立网络超时。它不改变
线协议、HTTPS 配置或探针语义，只让取消错误可稳定分类；原因、回归测试与验证
范围见 [v2.19.1 发布说明](docs/RELEASE_v2.19.1.md)。

**`v2.18.0` 的实验增量**是面向 fleet 节点的主动存活探测
`lc probe -config fleet.json [-node NAME] [-timeout 5s] [-samples N] [-rank] [-save-ranked NEW_FILE] [-json]`。它按顺序
对启用的节点发起真实 LC-1 会话，并在服务器完成认证准入后，通过新的加密
16 字节 nonce `PING` / `PONG` 控制帧确认双向存活，报告向上取整的握手总耗时
或失败原因。它不打开 SOCKS 目标流，不测网站、DNS、带宽或纯网络 RTT，也不
改变运行中 fleet 的连接、冷却或路由；探针要求同样支持新增控制帧的新中继，
旧中继会拒绝新帧。帧格式、兼容边界、退出码与 JSON 报告见
[docs/PROBE.md](docs/PROBE.md)，正式发布证据见
[v2.18.0 发布说明](docs/RELEASE_v2.18.0.md)。

**`v2.17.0` 的实验增量**是仅面向 lc 的**离线多节点订阅包**：
`lc subscription export -config fleet.json -out NEW_FILE [-format base64|plain]`
从 fleet 的启用节点生成完整 `lc://` 链接列表，`lc subscription import -file
PACK -dir NEW_DIR [-listen 127.0.0.1:1080]` 将其物化到新目录，生成可直接交给
`lc fleet` 的配置。导出只写新建的 `0600` 私有文件，拒绝覆盖；导入先在私有
暂存目录验证并整套提交，普通失败不留下目标或已写节点。包内有客户端私钥和
可选私有 CA；plain 与 base64 都不是加密或访问控制。它是离线密钥包，不是
在线订阅服务、后台自动刷新或第三方客户端表单，也不兼容 Clash、sing-box 等
订阅格式（`v2.39.0` 另有显式 `lc subscription follow` 前台自行拉取同一私有
格式，仍不是在线订阅服务）。格式、权限、恢复边界和验证范围见
[docs/SUBSCRIPTIONS.md](docs/SUBSCRIPTIONS.md)；正式标签验证与公开资产证据见
[v2.17.0 发布说明](docs/RELEASE_v2.17.0.md)。

**`v2.16.0` 的实验增量**是离线流量元数据报告
`lc traffic-report -pcap FILE [-json] [-max-packets N] [-max-flows N]`。
它只读取本地捕获文件（`v2.16.0` 起为 classic pcap，`v2.47.0` 起也接受
pcapng，`v2.48.0` 起文件还可为 gzip 压缩），不联网、不执行抓包内容、不解密也不改写文件；汇总
IPv4/IPv6 TCP、UDP 单向流的线上字节数、有效载荷字节数和包长/到达间隔
分布，供整形实验做可重复的抓包后分析。它不产生流量、不改变任何发送参数，
也不把分布差异归因成抗探测效果；真实浏览器拟合、LC-REALITY 和独立审计仍
未交付。支持的链路类型、解析口径和资源上限见
[docs/TRAFFIC_REPORT.md](docs/TRAFFIC_REPORT.md)。

`v2.15.0` 的实验增量是独立多节点入口 `lc fleet` 的可选冷却恢复探测
（`recovery_probe_seconds`，省略或 `0` 为关闭，正整数 `1..3600`）。开启后，
只在入口实际运行时、按设定间隔主动重试已到冷却截止时间的启用节点；成功
清除冷却与最近错误，失败重新开始完整冷却，累计失败计数保留。它复用原 LC
会话获取，不探测外部网站、DNS 或延迟，不迁移已建立连接，也没有新增面板
页面、CLI 状态接口或热迁移。旧 `fleet.json` 无须改动；旧版二进制不认识
新字段会严格拒绝，因此新版配置应交给新版 `lc`。语义与生命周期见
[docs/FLEET.md](docs/FLEET.md)，验证范围见
[v2.15.0 发布说明](docs/RELEASE_v2.15.0.md)。

**`v2.14.0` 的实验增量**是每个客户端的可选**有效载荷聚合限速**
（`traffic_rate_bytes_per_sec`，`0` 或省略为不限）。它只整形 `lcd` 面板
管理的已准入 LC-1 会话实际转发的 SOCKS 应用有效载荷，同一身份的上下行、
所有传输及 TCP/UDP 共享一个每进程令牌桶；不会限制握手、认证记录或外层
TLS/QUIC 开销，也不改变客户端 bundle、线协议、持久化配额、到期或并发名额。
TCP 会按流切片等待信用，普通 UDP 数据报等到筹足整包才发送，超过桶容量的
单个数据报可先欠债放行。因此它是有突发的本地发送背压与**软整形**，不是
物理链路硬限速、精确账单、按内容分类或 Brutal 带宽补偿。默认值保持完全不
限速；字段、单位、热更新与取消边界见
[docs/DASHBOARD.md](docs/DASHBOARD.md#有效载荷聚合限速实验性)。

**`v2.13.0` 的实验增量**为 `quic` 载体增加默认关闭的 lc 自有包信封：
`transport.lc_quic_packet_obfuscation` 可选 `none` 或 `salamander`，后者用
16–128 字节的 `lc_quic_packet_password` 经 BLAKE2b-256 派生密钥，对每份 UDP
数据报做随机 nonce 的 ChaCha20-Poly1305 认证加密和 0–3 字节随机填充。它只伪装
UDP 负载外形，报文开销 29–32 字节，适配 IPv6 最小 MTU；TLS 1.3 证书校验和
LC-1 双向身份仍是安全边界。`salamander` 只是 lc 自有 AEAD 档的保留名称，
**不是** Hysteria/sing-box 的原生 Salamander；`v2.29.0` 另增的
`salamander-native` 档才采用后者的包格式，仍不是完整 Hysteria2 互操作。
legacy 档不提供独立防重放、流量分类抗性、GSO/PMTU/ECN 优化或性能提升；共享
密钥会进入受保护的配置、bundle 与导出，默认普通 QUIC 完全不变。启用、关闭或
换密钥会关闭旧 QUIC 会话，客户端需重新下载 bundle。格式、校验、热切换与验证边界见
[docs/TRANSPORTS.md](docs/TRANSPORTS.md#实验性可选的-quic-包信封v2130)。

**`v2.11.0` 的实验增量**先交付了统一链接与浏览器启发式整形：
新 `lc init` 生成 `lc_traffic_profile: "browser"`，每记录随机追加最多 12 个
认证桶、真实写前 0..4 ms 抖动、空闲时 1..3 条 `CHAFF` 突发，以及首个真实帧前
的 1..3 条随机认证开头填充。它们是有界启发式参数，**没有**用真实浏览器抓包
拟合、没有改变固定长度握手，也没有独立审计；旧配置省略档位时完整保留原
互操作行为。`lc link` / `lc import-link` 提供 `lc://`（导入也接受 `lc1://`）
自包含节点链接，`v2.17.0` 起可打包为上述离线订阅文件。完整清单的正确性边界、兼容矩阵与逐项状态见
[docs/LC_VNEXT.md](docs/LC_VNEXT.md)；未完成项不存在于本版本，不能由名称推断。
实验性 `lc fleet -config fleet.json` 进一步提供单端口多节点入口：每个新 SOCKS5
连接按 `priority` 或 `round-robin` 选节点，会话获取失败后冷却并尝试其余节点。
可选 `recovery_probe_seconds` 在冷却到期后后台重试仅限冷却中的启用节点，默认
关闭；只恢复后续新连接的选择，不迁移已有连接，不是订阅、外部测速或 TUN；配置和故障
边界见 [docs/FLEET.md](docs/FLEET.md)。

> 当前为参考实现，尚未经过第三方安全审计；仓库只有隔离的记录层微基准，没有
> 端到端吞吐或抗封锁有效性证明。发布状态和测试结果以
> [GitHub Actions](https://github.com/LegspCpd/lc/actions) 和
> [Releases](https://github.com/LegspCpd/lc/releases) 为准。本版变更、验证范围
> 与限制见 [v2.29.0 发布说明](docs/RELEASE_v2.29.0.md)；前一发布见
> [v2.28.0 发布说明](docs/RELEASE_v2.28.0.md)，较早的面板热重载见
> [v2.21.0 发布说明](docs/RELEASE_v2.21.0.md)，可选 HTTPS 面板的
> 基础验收见 [v2.19.0 发布说明](docs/RELEASE_v2.19.0.md)，维护补丁见
> [v2.19.1 发布说明](docs/RELEASE_v2.19.1.md)。

## 自动更新（v2.7.0）

`lc update` 默认读取 `LegspCpd/lc` 的 `latest` 正式 Release，以运行中 `lc`
的编译版本与语义版本比较；预发布版不会被当作稳定更新。`-check` 只查询元数据，
不下载归档、不改任何文件：

```sh
lc update -check
lc update
```

安装到 `/usr/local/bin` 等系统目录时，需要对安装目录及其中 `lc`、`lcd` 有写权限；
例如用 `sudo lc update`。安装到用户目录时使用安装用户运行即可。更新器不会调用
`sudo`、写 systemd 或自行提权。成功后需要手动重启正在运行的 `lcd` 服务，例如
`sudo systemctl restart lc`；已启动的旧进程不会因文件替换自动换代码。

```sh
# 重装或回退到指定正式标签；这会校验、替换两个二进制
lc update -version v2.10.0 -force

# 安装器使用了非默认目录时，显式指定二进制所在目录
lc update -bin-dir /opt/lc/bin
```

GitHub 的公开 REST API 会按请求来源限流，共享 CI runner 或 NAT 出口可能返回
HTTP 403/429。自 `v2.13.1` 起，查询默认官方 API 时，`lc update` 会按顺序读取
`LC_UPDATE_TOKEN`、`GITHUB_TOKEN`、`GH_TOKEN` 中首个非空环境变量，将其作为
`Authorization: Bearer` **只发送给 Release 元数据请求**；归档、摘要下载保持
匿名，自定义 `-api-base` 不读取这些环境变量。令牌由调用者提供，`lc update`
不存储或打印它，也不会自行读取令牌文件。

例如在已经设置 `GH_TOKEN` 的受管环境可继续执行 `lc update -check` 或
`lc update`；也可为本次命令显式提供权限最小、短期有效的 `LC_UPDATE_TOKEN`。
系统级安装若要经 `sudo` 更新，令牌必须按本机 sudoers 的环境保留策略传入
更新进程；不要把令牌拼到命令行或提交到仓库。普通用户安装无需 `sudo`。无效、
过期或仍被限流的请求会在下载和替换之前失败；这一可选认证不保证公共下载的
可用性，也没有改变摘要校验、逐文件替换或回滚边界。

更新流程与约束：

1. 从 GitHub Releases API 读取标签和资产列表，只接受 `vMAJOR.MINOR.PATCH`
   与可选预发布后缀；普通升级只选比当前版本更新的正式版。归档与摘要名由
   `linux` 或 `android` 加当前 Go 架构严格确定，下载链接必须为 HTTPS
   （仅回环测试允许 HTTP）。
2. 元数据、摘要、归档、单个二进制和解包总量分别受 4、0.064、160、96、256 MiB
   上限约束；归档最多 512 项。只从与目标归档根目录及名称完全匹配的普通文件
   成员中提取 `lc` 和 `lcd`；其他成员被忽略且不解包，目标成员重复、不是
   普通文件，或任何成员路径穿越时拒绝整个归档。
3. 校验下载归档的 SHA-256 必须与 Release 中同名 `.sha256` 一致；不一致时在
   暂存目录阶段就拒绝。随后分别运行候选 `lc version` 与 `lcd -version`，核对
   输出含目标标签，单次探针超时 15 秒，失败不触碰已安装文件。
4. 在同一安装目录创建仅当前用户可访问的暂存目录，复制两个旧二进制作回滚备份，
   并保留原权限的可执行位。先在进程内验证并准备候选，再用重命名逐文件替换。
   任一替换出错时，按相反顺序从备份恢复该阶段涉及的每个文件；只有全部恢复成功
   才报告 `previous binaries were restored`。若回滚本身失败，会返回组合错误并
   非零退出，不能把它当成安全回退。成功后清除暂存/备份，不更改数据目录。

这不是组原子事务：两个文件是先后替换的；进程被强杀、主机掉电或文件系统损坏
不保证自动恢复，也没有跨重启的回滚日志。内核或文件系统拒绝重命名、安装目录
只读、权限不足、GitHub API 限流或网络失败都会报错。SHA-256 摘要与归档来自
同一 Release，未使用独立的离线签名密钥或 TUF 更新元数据，因此不能抵御仓库
或发布账号被攻陷后同时替换两者的情形。当前没有后台自动检查、自动更新、
更新通知或自动服务重启；`v2.8.0` 的外发 Webhook 只订阅面板生命周期事件，
不参与更新判定，也不代表安装器已在后台自动更新。这些限制不影响它在正常运行
条件下拒绝摘要不符的下载并恢复已覆盖的文件。

自动测试在 `internal/selfupdate` 的本地 HTTP 回环测试服务上验证版本比较、
只检查不落盘、摘要篡改拒绝、候选失败不改动、正常替换与权限保留，以及第二个
文件替换失败后的双文件回滚；`v2.13.1` 还验证可选凭据只进入元数据请求、
不会进入归档/摘要下载、HTTP 403 指引不回显令牌，以及 CLI 的环境变量优先级
和自定义 API 不继承环境凭据。`v2.50.1` 另覆盖归档成员上限的边界：恰好 512
项可完整提取、513 项在提取二进制前被拒绝；发布打包脚本则在候选与标签验收
中强制新归档不超过 64 项，以保证仍使用旧上限的已安装更新器可以升级。
真实公开 Release 的安装证书、下载与更新行为只在
GitHub Actions 的一次性 Linux amd64 runner 上验收；Android 只交叉编译和静态
校验，未在设备上执行更新。

`lc update` 只替换 `lc` 与 `lcd`；rootless 安装的 `lc-user` 管理脚本随安装归档
发布，重新运行 `deploy-rootless.sh` 或 `install.sh` 才会更新它，不影响自更新对
两个主二进制的校验、回退与服务重启边界。

## Web 控制台（v2.8.0 起）

### 启动

先安装包含 Web 控制台的版本（这里固定 `v2.10.0`，或省略版本以获取最新正式版）：

```sh
curl -fsSL https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/install.sh | env LC_VERSION=v2.10.0 sh
export PATH="$HOME/.local/bin:$PATH"
```

在一个持久目录启动；`-host` 必须是客户端可达的域名或 IP，首次启动后固定：

```sh
lcd -data-dir "$HOME/.local/share/lc" \
    -host relay.example.com \
    -relay-listen :443 \
    -panel-listen 127.0.0.1:2095
```

首次启动会在数据目录生成：

- `server.key`、`panel.json` 和 `server.json`。`panel.json` 包含尚未设置的
  管理员密码字段及客户端身份；**创建首个客户端后它就会包含客户端私钥种子**，
  必须按服务器机密保护，不能公开或提交到 Git。
- `fullchain.pem`、`privkey.pem`：默认是不受公共 CA 信任的自签证书，同时作为
  客户端 bundle 内的私有信任锚。也可以传入 `-tls-cert` / `-tls-key` 使用自己的
  证书；注意客户端 `ca_file` 需要与所用证书链匹配，公信证书可移除它。
- `stream_path`：首次启动随机生成、保存在 `panel.json` 中的中继路径。不要公开
  数据目录或包含完整连接 URL 的诊断信息。

默认控制台只监听回环地址的**明文 HTTP**。本机打开 `http://127.0.0.1:2095`；
远程服务器通过 SSH 隧道访问，不要把明文 `2095` 直接暴露到公网：

```sh
ssh -L 2095:127.0.0.1:2095 user@relay.example.com
```

需要直接 HTTPS 入口时，可显式设置 `LC_PANEL_TLS_LISTEN`（命令行
`-panel-tls-listen`）；仅设置它时复用中继证书，也可同时配置
`LC_PANEL_TLS_CERT` / `LC_PANEL_TLS_KEY`（或对应 `-panel-tls-cert` /
`-panel-tls-key`）指定独立证书。独立证书和私钥必须成对提供，HTTPS 监听关闭时
不接受多余的证书选项。需要为这个 HTTPS 入口要求客户端证书时，另设
`LC_PANEL_TLS_CLIENT_CA`（`-panel-tls-client-ca`）为显式 CA PEM 信任包；
它不会保护同时运行的回环明文入口。两种部署脚本只在新安装的环境文件里写入
空默认项，已有安装请手工编辑；rootless 的 HTTPS 端口也必须在 `1024..65535`。
`v2.21.0` 可选 `LC_PANEL_TLS_RELOAD_SECONDS`（`1..86400`）轮询显式独立面板
证书/私钥和/或显式客户端 CA，默认关闭；复用中继证书不会让它被轮询更新，
已有 TLS 连接也不会被关闭。默认明文入口仍在，证书签发/续期、自动跳转、
CRL/OCSP 与防火墙仍需自行处理，详见 [docs/PANEL_HTTPS.md](docs/PANEL_HTTPS.md) 与
[docs/PANEL_MTLS.md](docs/PANEL_MTLS.md)。

`v2.51.0` 可选 `LC_LOGIN_THROTTLE_FAILURES`（`-login-throttle-failures`，默认
`0` 关闭，允许 `1..100`）与 `LC_LOGIN_THROTTLE_SECONDS`（`-login-throttle-seconds`，
默认 `300`，启用时须 `1..86400`）为内嵌面板开启默认关闭的实验性每账户登录
失败节流：同一账户连续失败达到阈值的那次在完成本次校验与约 180 ms 延迟后
返回 `429` 与整数秒 `Retry-After`，随后锁定窗口内的请求直接返回同样的
`429`，不运行口令哈希、不等待、不建会话，即使口令正确也拒绝；
阈值内失败仍为约 180 ms 后 `401`，完整成功后清除计数。表仅在内存、最多
1024 个键、空闲过期、满时先清过期再淘汰最旧，重启清空；只按尝试的账户名
而非来源 IP 计数，不防分布式猜测或对已知账户名的临时锁定拒绝服务，默认
`0` 完全保持原行为。两种部署脚本只为新安装的环境文件预置空项，已有安装
请手工编辑并重启。字段、状态机与边界见
[docs/DASHBOARD.md](docs/DASHBOARD.md#管理员登录失败节流v2510实验性)。

**`v2.53.0` 的实验增量**是为 `v2.52.0` 命名账户可选 TOTP 增加**一次性恢复码**：
启用 TOTP 时由系统 CSPRNG 生成 10 枚互不相同的 10 位 Crockford 风格 Base32
恢复码（不含 `I`/`L`/`O`/`U`，显示为 `XXXXX-XXXXX`），只在确认响应的
`recovery_codes` 中明文返回一次；每枚以 16 字节随机盐的 HMAC-SHA256 键控摘要
保存在 `panel.json`，不保存明文。已启用 TOTP 的命名账户在口令正确后可在登录
请求附带 `"recovery_code":"…"`（去首尾空白后非空时优先于 `totp`），不区分
大小写并接受带连字符、无连字符或空格分隔；匹配成功先原子落盘移除该枚摘要
再创建会话，同一码重放、旧码或畸形码返回
`401 {"error":"invalid recovery code","code":"invalid_recovery_code"}`，
落盘失败返回 `500` 且不建会话、不消耗该码。管理员可在两步验证对话框查看
剩余未使用数量并重新生成整套恢复码（`POST /api/operators/{id}/totp/recovery-codes`），
旧未使用码立即失效而当前会话与验证器继续有效；关闭 TOTP 一并清除恢复码盐
与摘要。恢复码错误/重用计入 `v2.51.0` 默认关闭的可选登录节流；确认启用与
重新生成仅在响应中一次性返回明文，审计只记元数据（新增
`operator.totp_recovery_regenerate`），绝不含明文恢复码、盐、摘要、密钥或
动态码。未启用 TOTP 的命名账户与内置主管理员仍仅口令，没有新启动参数或
环境变量；恢复码只是可选 TOTP 的备用第二因子，不是无需管理员的自助找回、
强制 MFA、防钓鱼认证或对主管理员口令/主机的保护。字段、API 与边界见
[docs/DASHBOARD.md](docs/DASHBOARD.md#命名运维账户可选totpv2520实验性) 和
[docs/RBAC.md](docs/RBAC.md)；实际发布证据见
[docs/RELEASE_v2.53.0.md](docs/RELEASE_v2.53.0.md)。

**`v2.52.0` 的实验增量**是为命名 `admin`/`viewer` 账户提供**默认关闭、可选**
的 RFC 6238 TOTP 第二登录因子（HMAC-SHA1、6 位、30 秒周期，接受 ±1 步）。
未登记的命名账户仍只需口令，内置主管理员始终只使用口令，不参与登记或动态码
校验。管理员可在“运维账户”页为命名账户生成一次性 Base32 设置密钥和
`otpauth://` URI（不生成二维码），再以当前动态码确认启用；确认成功撤销该
账户既有会话但不消耗确认码。启用后登录先校验口令，口令正确才要求动态码；
缺失、格式错误、校验失败或重放返回带 `code` 的 `401`，口令错误仍为通用
`invalid credentials`。登录成功时先把最高已接受时间步原子写入 `panel.json`
再创建会话，重复或更旧时间步被拒绝且重启后仍有效；动态码校验通过但已用步
落盘失败返回 `500` 且不建会话。管理员可随时关闭 TOTP、清除密钥并撤销该账户
全部会话，恢复纯口令登录。缺失/错误/重放的动态码计入 `v2.51.0` 默认关闭的
可选登录节流；开始登记、确认启用、关闭分别写元数据审计，绝不含设置密钥、
URI 或动态码。没有新启动参数或环境变量；TOTP 密钥与 Webhook 签名密钥同级，
以明文随权限 `0600` 的 `panel.json` 保存，旧版 `lcd` 不识别这些字段，会按
仅口令接受已启用账户并在下次保存时丢弃字段。这是命名运维账户的可选第二
因子，不是强制 MFA 策略、恢复码、WebAuthn/通行密钥、短信/邮件验证码、OIDC
或防钓鱼认证；持有管理员会话者可登记或关闭任意命名账户的因子，内置主管理
员口令始终可绕过，因此它不防御主管理员口令泄露、管理员会话被盗、主机被控
或离线读取 `panel.json`，也不保护 LC-1 客户端接入。字段、状态机、API 与边界
见 [docs/DASHBOARD.md](docs/DASHBOARD.md#命名运维账户可选totpv2520实验性) 和
[docs/RBAC.md](docs/RBAC.md)；实际发布证据见
[docs/RELEASE_v2.52.0.md](docs/RELEASE_v2.52.0.md)。

首次打开设置管理员密码（10–128 个字符），之后登录。密码仅以加盐的 Argon2id
验证器保存；从旧版本升级后会在首次成功登录时自动迁移。在“客户端”页新建身份，
保存只显示一次的私钥种子并下载 bundle；解压后运行：

```sh
lc client --config ./client.json
```

客户端默认在本机 `127.0.0.1:1080` 提供 SOCKS5；bundle 已包含 `lc` 所需的
`client.json`、`client.key` 与 `ca.pem`。如果你在防火墙/云安全组后，需要自行
放行公网 TLS 端口；`400`/`502` 等运行错误请查看 `lcd` 日志。

### 控制台边界

- “停用”、删除或“轮换”会立即撤销旧身份**新建会话**的资格；已经建立并正在
  传输的会话不会被这些操作强制断开，直到其结束或服务重启。立即驱逐全部客户端
  会话应重启 `lcd`，并先确认没有其他有效身份继续使用。“客户端”页的“访问设置”
   是另外两条主动约束：到期会中断已建立的到期会话；降低并发上限会撤销较新的
   超额会话。它们仅统计已认证的 LC-1 会话，不是设备指纹，本身也不是带宽限速。
   有效载荷配额是独立的持久化软预算，见
   [docs/DASHBOARD.md](docs/DASHBOARD.md#有效载荷配额v2120)。另有默认关闭的
   服务端有效载荷聚合限速（`v2.14.0` 实验能力）：它按上下行对已准入的 LC-1 会话施加本地发送背压，
   不改变线协议或客户端 bundle，也不是物理链路或外层开销的硬限速；算法、范围
   与实验边界见 [docs/DASHBOARD.md](docs/DASHBOARD.md#有效载荷聚合限速实验性)。
- 管理员会话保存在内存，服务重启后需重新登录；在线人数、有效载荷、记录和开销
  也按进程生命周期统计，重启归零。只计入已认证并通过准入的 LC-1 会话；有效
  载荷仅计成功转发的应用字节，开销是认证记录字节减有效载荷，不含外层协议与
  TLS。旧 observer 的 `rx_bytes`/`tx_bytes` 仍是会话关闭后归档的 LC-1 记录
  累计，不含外层协议与 TLS；它不提供活跃快照，不能替代新字段做实时拆分，
  也不能当持久化账单。`last_seen` 是会话事件时间，不表示持续在线探测。
  有效载荷配额计数是单独的持久化例外，但它只是可丢失未落盘尾数的软预算，
  同样不能当账单。
- 面板不提供自动 TLS 签发/续期或通用证书生命周期管理、HTTP 自动跳转、
  mTLS 证书到管理员身份映射、OIDC/通用强制 MFA/审计日志；`v2.24.0` 仅提供内置面板的
  命名账户与 `admin`/`viewer` 服务端 RBAC，详见 [docs/RBAC.md](docs/RBAC.md)，
  也不提供 CRL/OCSP 自动撤销、持久化流量账本或完整计费审计。`v2.52.0` 只为
  命名账户提供默认关闭的可选 TOTP 第二因子（密钥明文随 `panel.json` 保存，
  内置主管理员仍为纯口令），`v2.53.0` 为该可选 TOTP 增加仅保存加盐键控摘要
  的一次性恢复码；它们不是强制多因子、防钓鱼认证或对主管理员口令/主机的保护。`v2.19.0`
  的可选 HTTPS 监听是直接访问基础，`v2.20.0` 可另设显式客户端 CA 门禁；
  `v2.21.0` 可轮询显式管理证书/CA，不懂中继证书和复用模式，也不处理跨文件
  代际配对或已建立连接；这些版本都不会替部署者配置证书或防火墙，也不保护
  默认回环明文端口。默认自签
  证书适合预览/受控客户端，正式站点请使用受信证书并限制面板与中继的暴露面。
- “生命周期通知”默认关闭。Webhook URL 可能内含第三方令牌，保存后只显示
  `https://主机/…`，不再返回完整路径或查询串；该 URL 随 `panel.json` 以
  `0600` 保护，但没有独立加密。可选的 HMAC-SHA256 签名默认关闭，签名密钥同样
  只写保存在 `panel.json` 中；它不加密事件、不提供自动时间窗/重放保护或密钥
  管理服务，未配置时也无发送方认证。通知只记录操作元数据，不保证远端收到、
  不重放历史、不发送管理员登录事件，不要把接收端当作审计系统。
- 这仍然是独立 LC-1 协议。新增的载体和指纹改变外层形状，但不会把节点变成
  Xray/REALITY、Shadowsocks、Trojan、AnyTLS 或 Hysteria 的原生实现，也不保证
  穿透特定网络。切换后旧客户端不会自动迁移：在“传输与指纹”保存设置，给客户端
  重新下载 bundle 并重连；未完成切换的旧会话可继续到结束或服务重启。使用哪个
  载体、切换哪个指纹及其它边界见 [docs/TRANSPORTS.md](docs/TRANSPORTS.md)，GFW
  对抗研究见 [docs/RESEARCH.md](docs/RESEARCH.md)。
- 更完整的威胁边界、API 和运维说明见 [docs/DASHBOARD.md](docs/DASHBOARD.md)。
- 安装器、systemd 服务化与 3x-ui、Hysteria、Docker 官方脚本的只读取证对照见
  [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)；正式 Release 的安装验证记录见
  [docs/DEPLOYMENT_SMOKE.md](docs/DEPLOYMENT_SMOKE.md)。

## 安装

Release 资产是**免安装的 Linux 与 Android 可执行档**：`v2.1.0` 起的 `.tar.gz`
归档包含 `lc` 与 `lcd`、许可证和文档；`v2.10.0` 起 Linux 归档还带 `lc-user`
管理脚本。`v2.50.1` 起文档成员为运维手册与当前版本的发布说明，历史发布说明
保留在仓库与 Releases 页面而不装入新归档，以维持旧更新器的 64 项兼容预算；
所有归档都不包含安装器或运行时依赖。本项目不再提供
Windows 或 macOS 构建。发布由推送 `v*` 标签自动触发，只有前端类型检查/构建、Linux
原生测试、竞态测试、格式检查和全部 Linux/Android 交叉编译均成功后才创建 Release。
带 `-rc` 等预发布后缀的标签会创建 prerelease，不会覆盖稳定版的 `latest`。

### Linux

自动识别架构、下载、校验 SHA-256，把 `lc` 与 `lcd` 安装到 `~/.local/bin`；
在 Linux 归档带有 `lc-user` 时也一并安装该可选脚本（不会自动启动服务）：

```sh
curl -fsSL https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/install.sh | sh
```

只想要两个二进制、不安装用户态管理脚本时，向安装器传入
`LC_INSTALL_USER_HELPER=0`（Android 归档本来就不含它）。`deploy.sh` 的
root-assisted systemd 安装由系统服务管理，亦会自动禁用此 helper。

安装到系统目录或指定版本、架构：

```sh
# 安装到 /usr/local/bin；目录需要当前用户可写
curl -fsSL https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/install.sh | sudo env LC_INSTALL_DIR=/usr/local/bin sh

# 固定版本；版本号可以写 v2.10.0 或 2.10.0
curl -fsSL https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/install.sh | env LC_VERSION=v2.10.0 sh

# 显式选择归档架构（amd64/arm64/386/arm/loong64/mips/mipsle/mips64/mips64le/ppc64/ppc64le/riscv64/s390x）
curl -fsSL https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/install.sh | env LC_ARCH=arm64 sh
```

如果 `~/.local/bin` 不在 `PATH`：

```sh
export PATH="$HOME/.local/bin:$PATH"
lc version
```

#### 一键部署为 systemd 服务

在带 systemd 的 Linux 主机上，第一条命令会安装最新正式版的 `lc`/`lcd` 到
`/usr/local/bin`，创建无登录权限的 `lc` 服务账户，首次生成配置，注册并启动
`lc.service`，最后通过回环地址上的 `/api/health` 确认服务已就绪：

```sh
curl -fsSL https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/deploy.sh \
  | sudo env LC_HOST=relay.example.com sh
```

`LC_ARCH` 可省略（默认按本机 `uname -m` 自动识别 Linux 架构），也可显式设为与
Release 一致的 13 个 Linux 架构之一。`LC_HOST` 是客户端连接用的公网域名或 IP，
仅首次部署必填；重新运行同一条命令即升级二进制、重新加载 systemd 并重启服务，
不会覆盖已有的 `/etc/lc/lc.env`、数据、证书或客户端身份。

默认布局与行为：

| 项目 | 默认值 |
| --- | --- |
| 可执行文件 | `/usr/local/bin/lc`、`/usr/local/bin/lcd` |
| 持久数据（`0700`） | `/var/lib/lc` |
| 环境文件（仅首次写入） | `/etc/lc/lc.env` |
| systemd 单元 | `/etc/systemd/system/lc.service` |
| 服务账户 | 系统用户/组 `lc`，无登录 shell、只授予 `CAP_NET_BIND_SERVICE` |
| 公网中继 | TLS TCP `:443` 与 UDP/QUIC `:443`；证书缺失时首次启动自动生成自签证书 |
| 管理面板 | 默认明文 HTTP，仅监听 `127.0.0.1:2095`，无公网暴露；可选 HTTPS 监听默认关闭 |

部署后通过 SSH 隧道完成首次管理员设置：

```sh
ssh -N -L 2095:127.0.0.1:2095 user@relay.example.com
# 在本机浏览器打开 http://127.0.0.1:2095
systemctl status lc.service
journalctl -u lc.service -f
```

默认自签证书适合先跑通私有客户端；正式域名请在 `/etc/lc/lc.env` 设置
`LC_TLS_CERT`、`LC_TLS_KEY`（需重启服务）；可选 HTTPS 面板的
`LC_PANEL_TLS_LISTEN`、独立证书项与可选客户端 CA 见
[docs/PANEL_HTTPS.md](docs/PANEL_HTTPS.md)、[docs/PANEL_MTLS.md](docs/PANEL_MTLS.md)。
使用 QUIC 时还需在防火墙/云安全组
同时放行 `443/tcp` 与 `443/udp`（仅用 TCP 载体可只开 TCP）。
可用 `LC_PORT`、`LC_PANEL_PORT` 避开已占用端口，或用 `LC_VERSION` 固定版本。
如自定义了 `LC_BIN_DIR`、`LC_DATA_DIR`、`LC_ENV_FILE`、`LC_UNIT_FILE`、
`LC_SERVICE_NAME` 等路径/名称，后续升级请传入相同覆盖值。脚本支持 `apt-get`、
`dnf`、`yum`、`apk`、`pacman`、`zypper` 补齐缺失的下载/校验工具；非 systemd
系统、Android/Termux 会明确退出而不伪装成已启动服务，Android 请使用下面的
Termux 二进制安装方式。验收流水线的浏览器与发布安装作业在 GitHub 托管的
Ubuntu 24.04 runner 上真实执行首次安装、systemd 启动、健康检查、未登录 API
拒绝、二次升级与持久化校验，并在结束后清理临时服务和测试状态。

卸载服务和默认安装（不会留下用户或数据）：

```sh
sudo systemctl disable --now lc.service
sudo rm -f /etc/systemd/system/lc.service /usr/local/bin/lc /usr/local/bin/lcd
sudo rm -rf /etc/lc /var/lib/lc
sudo userdel lc 2>/dev/null || true
sudo groupdel lc 2>/dev/null || true
sudo systemctl daemon-reload
```

#### 无 Root 用户态部署（`v2.10.0`）

没有 root、不能使用 sudo，或不想改动系统目录时，用同一个公开仓库的用户态入口。
它以**当前普通登录用户**安装并运行 `lc`/`lcd`，不会自动用 sudo 安装依赖，也不会
创建系统账户、systemd 系统单元或 capabilities：

```sh
curl -fsSL https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/deploy-rootless.sh \
  | env LC_HOST=relay.example.com sh
```

上面是当前用户自己的 `curl`，**不要**在它前面加 `sudo`。`LC_HOST` 是首次引导的
客户端可达域名或 IP 字面量，不接受 URL scheme、路径或端口。交互式终端里首次安装
会依次询问公网地址、公网中继端口和本机面板端口，回车接受默认值；`CI` 或
`LC_NONINTERACTIVE=1` 下改用主网卡地址与默认端口。稍后想换个域名、端口或清理
安装，可用 `lc-user` 管理；面板负责传输、客户端、流量设置与通知，**自定义 TLS
证书路径仍由环境文件里的 `LC_TLS_CERT`/`LC_TLS_KEY` 配置**，不是在浏览器中上传。

rootless 只支持普通 Linux 用户会话；Android/Termux 仍只能用上面的二进制安装器。
它需要事先存在 `curl` 或 `wget`、`tar` 以及 `sha256sum` 或 `shasum`；缺少时明确
报错退出，不会偷偷提权。建议确认服务账户可以 `scp`/SSH 登录自己的账号，默认
中继端口未被云防火墙或安全组遮挡。

默认布局与行为：

| 项目 | rootless 默认值 |
| --- | --- |
| 可执行文件 | `~/.local/bin/lc`、`~/.local/bin/lcd`、`~/.local/bin/lc-user` |
| 持久数据（`0700`） | `${XDG_DATA_HOME:-~/.local/share}/lc` |
| 运行状态与日志（`0700`） | `${XDG_STATE_HOME:-~/.local/state}/lc` |
| 环境文件（仅首次写入，`0600`） | `${XDG_CONFIG_HOME:-~/.config}/lc/lc.env` |
| 用户 systemd 单元（仅该模式） | `${XDG_CONFIG_HOME:-~/.config}/systemd/user/lc.service` |
| 进程身份 | 安装者本人的普通 UID；无 root、无 `CAP_NET_BIND_SERVICE` 或其他授权 |
| 公网中继 | TCP TLS `:8443` 与 UDP/QUIC `:8443`；默认自签证书，缺证书时首启生成 |
| 管理面板 | 默认明文 HTTP，仅 `127.0.0.1:2096`；HTTPS 监听默认关闭，任何新增监听都不会自动开防火墙 |
| 配置档位标识 | 环境文件 `LC_PROFILE=rootless`，命令行 `-profile rootless` |

`8443/tcp` 和 `8443/udp` 都由当前用户绑定，因此必须 ≥1024；要对外使用 443 或
其他低端口时，应由管理员另行配置路由器/云负载均衡或防火墙端口转发，不能把
rootless 进程提升到特权端口。使用 QUIC 载体时记得放行 UDP；管理面保持回环，
远程操作仍用 SSH 隧道：

```sh
ssh -N -L 2096:127.0.0.1:2096 user@relay.example.com
# 本机浏览器打开 http://127.0.0.1:2096
```

可用 `LC_PORT`、`LC_PANEL_PORT` 在**首次安装**时替换默认端口，或通过
`LC_DATA_DIR`、`LC_STATE_DIR`、`LC_ENV_FILE`、`LC_UNIT_FILE`、`LC_BIN_DIR`、
`LC_SERVICE_NAME` 自定义隔离布局。端口范围均为 `1024..65535` 且互不相同；
它们是首次引导值，已有安装重跑时保留下来的环境文件优先。自定义路径后，
后续调用 `lc-user` 也必须传入相同的路径/服务名覆盖值。安装器在写任何文件前
拒绝 root、临时目录、其他系统目录、符号链接、互相重叠的目录，以及带无关内容
的非空目录，避免升级或卸载误删其他数据。

**服务管理。** 安装器优先用本会话可访问的 `systemctl --user`；它只启用用户级单元，
进程仍然以调用者 UID 运行，并设置 `NoNewPrivileges`、禁止提权文件、只读系统路径
与仅数据目录可写等防护。用户级 systemd 可以在登录时拉起服务；
开机无人登录也启动需要管理员单独开启 [systemd lingering](https://www.freedesktop.org/software/systemd/man/latest/loginctl.html#enable-linger%20USER)，安装器不会代为执行
`sudo`。若当前 shell 没有可用的用户 systemd/D-Bus，安装器自动降级到普通后台
进程并记录 `STATE_DIR/lcd.log`；此模式不会在崩溃或重启后自动拉起，需要在登录后
运行 `lc-user start`。也可在首次部署或切换时显式设置
`LC_SERVICE_MANAGER=systemd-user` 或 `background`；`auto` 会保留既有的可用模式。

日常命令（`~/.local/bin` 通常已在登录 shell 的 `PATH` 中；没有时写绝对路径）：

```sh
lc-user status          # 默认动作；活动时退出 0，背景模式未运行返回非零
lc-user logs            # 背景日志或 journalctl --user；可用 LC_LOG_LINES 调整行数
lc-user restart         # 升级后或手动改环境文件后重启
lc-user stop
lc-user start           # 重启机器后，background 模式需要这一步
lc-user uninstall       # 先停止，再删除本安装器创建/覆盖的 rootless 资源
```

**升级与配置保留。** 重跑同一条 `deploy-rootless.sh`（可固定 `LC_VERSION`）会重新
校验并替换 `lc`/`lcd`/`lc-user`，保留已有 `lc.env`、数据目录、证书、客户端身份、
面板设置和所选管理器，然后重启并检查新版本健康。重装不会清除管理员密码或撤销
列表；要保留历史请先备份数据，不要只备份二进制。`lc update` 自更新仍可用，但
只替换两个主二进制，不更新 `lc-user` 或 unit；管理脚本升级来自安装器。旧版
Linux Release 没有 `lc-user` 时 `scripts/install.sh` 仍能安装两个二进制。

**卸载边界。** `lc-user uninstall` 只处理当前用户拥有的这些安装资源，使用
`LC_DATA_DIR`、`LC_STATE_DIR`、`LC_ENV_FILE` 等覆盖时必须与安装时一致。它在
停止任何进程之前验证两个专用目录确带 `.lc-rootless-install` 标记、非符号链接、
非 HOME/临时/系统目录；用户 systemd 模式下如果无法停止单元，会报错并保留文件。
校验通过后删除数据、状态/日志、环境文件、用户 unit 和 `BIN_DIR` 下的 `lc`、
`lcd`、`lc-user`，只尝试 `rmdir` 空的父目录。不要把这个 helper 指向个人主目录、
共享目录或手工在无关目录写标记；它会停机并不可逆删除该安装的数据、证书与客户端
私钥。以上是操作清理安全，不是对同 UID 恶意程序的隔离：rootless 进程仍能访问
该登录用户本来可访问的文件；需要更强主机隔离时应由管理员另设专用账户、容器或
最小权限服务，而不是把普通用户进程当作沙箱。root-assisted 的 `lcd` 实际也是以
受限的专用 `lc` 账户运行；“rootless”指不借 root 权限完成部署，而不是匿名承诺。

### Android（Termux）

Android 支持的是在 [Termux](https://termux.dev/) 中运行的 `lc` / `lcd` 命令行
二进制，不是 APK，也不包含 Android VPNService 或系统前台服务；Android 归档
不含 rootless 的 Linux shell helper，且不在 Android 上运行主机安装器。安装脚本通过
Termux 环境识别 `android` 目标，接受 `arm64`、`arm`（ARMv7）、`amd64` 和 `386`：

```sh
curl -fsSL https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/install.sh | env LC_INSTALL_DIR="$PREFIX/bin" sh
lc version
lcd -version
```

固定版本或显式选择 ABI：

```sh
curl -fsSL https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/install.sh | env LC_VERSION=v2.10.0 LC_ARCH=arm64 LC_INSTALL_DIR="$PREFIX/bin" sh
```

也可用 `LC_OS=android` 显式覆盖目标系统。安装到 `$PREFIX/bin` 可省去修改 `PATH`。
Android 对后台进程的回收比桌面 Linux 更激进；长时间运行请自行使用 Termux 的会话
保活方式，并避免绑定无权限的低端口。Android 是独立于 Linux 的 `GOOS=android`
目标；Go 的 Android 端口要求外部 cgo 链接，因此 CI 使用 Ubuntu runner 预装的
Android NDK clang，以 API 24（Android 7.0+）交叉编译四个 ABI。CI 只编译和检查
归档/构建元数据，不在真实 Android 设备或模拟器上执行。

安装器只接受上述 Linux/Android 平台和架构；不匹配时给出非零退出状态。发布脚本不
执行任何目标架构的程序。校验和只能发现下载损坏，资产与校验和位于同一 Release，
不能替代发布渠道的信任或代码签名。

### 手动下载与校验

从 [Releases](https://github.com/LegspCpd/lc/releases/latest) 下载稳定命名的资产：

| 目标 | 归档 |
| --- | --- |
| Linux x86-64 | `lc-linux-amd64.tar.gz` |
| Linux ARM64 | `lc-linux-arm64.tar.gz` |
| Linux x86 | `lc-linux-386.tar.gz` |
| Linux ARMv7（`GOARM=7`） | `lc-linux-arm.tar.gz` |
| Linux LoongArch64 | `lc-linux-loong64.tar.gz` |
| Linux MIPS / MIPS LE | `lc-linux-mips.tar.gz` / `lc-linux-mipsle.tar.gz` |
| Linux MIPS64 / MIPS64 LE | `lc-linux-mips64.tar.gz` / `lc-linux-mips64le.tar.gz` |
| Linux ppc64 / ppc64le / riscv64 / s390x | 对应的 `lc-linux-<arch>.tar.gz` |
| Android ARM64（Termux） | `lc-android-arm64.tar.gz` |
| Android ARMv7（Termux，`GOARM=7`） | `lc-android-arm.tar.gz` |
| Android x86-64 / x86（Termux） | `lc-android-amd64.tar.gz` / `lc-android-386.tar.gz` |

每个归档旁有 `.sha256`，另有汇总 `SHA256SUMS`。Linux 示例：

```sh
curl -fLO https://github.com/LegspCpd/lc/releases/latest/download/lc-linux-amd64.tar.gz
curl -fLO https://github.com/LegspCpd/lc/releases/latest/download/lc-linux-amd64.tar.gz.sha256
sha256sum -c lc-linux-amd64.tar.gz.sha256
tar -xzf lc-linux-amd64.tar.gz
./lc-linux-amd64/lc version
```

## 快速开始

需要一个真实域名和 CA 签发的证书。`lc init` **不生成** TLS 证书；把证书放到配置
目录后启动。以下 `:443` 需要相应端口权限，实验时可改小端口并同步修改
`server.json` 的 `listen` 与客户端 `server_url`。

```sh
# 1. 生成两套配置、服务器/客户端各一把 Ed25519 密钥；不会覆盖已有文件
lc init -dir ./state -host relay.example.com

# 2. 将 CA 签发的证书按 server.json 中的文件名放到 ./state
#    默认：./state/fullchain.pem 与 ./state/privkey.pem

# 3. 服务器端；配置里的相对路径以 server.json 所在目录为基准
lc server -config ./state/server.json
```

把 `client.json` 与 `client.key` 通过可信通道交给客户端；**不要**把 `server.key`
或 `client.key` 放进仓库/Release。客户端：

```sh
lc client -config ./state/client.json
curl --socks5-hostname 127.0.0.1:1080 https://example.com/
```

也可以从现有客户端配置导出一次性节点链接，在另一目录导入；链接内含客户端
私钥及可选私有 CA，按密码同等敏感处理，不要粘贴到公开聊天或日志：

```sh
lc link -config ./state/client.json -name "东京-01"
lc import-link -link 'lc://…' -dir ./imported -name "东京-01"
lc client -config ./imported/client.json
```

导出器接受 `lc://` 链接并始终输出带 `lc_` 字段名的版本化 payload；导入器同时
接受 `lc://` 与 `lc1://`。不会覆盖已有文件，新建目录/文件分别用 `0700/0600`。
单链接本身不是订阅包，也不包含服务器证书或自动决定 TUN/路由。`v2.17.0`
新增的 `lc subscription export/import` 可将多个私有链接离线打包/导入为新
fleet，见 [离线订阅包](docs/SUBSCRIPTIONS.md)；它不提供在线拉取或第三方订阅
兼容性，`base64` 也只是编码而非加密。

客户端 SOCKS5 默认监听 `127.0.0.1:1080`，默认仍支持无认证的 CONNECT 与 UDP
ASSOCIATE；显式配置本地凭据后则先进行 RFC 1929 用户名/密码认证。它没有为
本地监听自动配置防火墙；**不要**把无认证监听设为公网接口。UDP 可由支持 SOCKS5
UDP 的客户端使用，`curl` 只用于验证 TCP。需要代理域名解析时使用
`--socks5-hostname`。认证的配置、客户端支持与安全边界见
[docs/LOCAL_SOCKS5_AUTH.md](docs/LOCAL_SOCKS5_AUTH.md)。

## 配置

配置文件是严格 JSON，拒绝未知字段。`init` 为所有私有材料使用 `0600` 权限，目录
使用 `0700`（新建时）。相对文件路径相对配置文件目录解析。

`server.json`：

| 字段 | 含义 |
| --- | --- |
| `listen` | HTTPS 监听地址，默认模板为 `:443` |
| `server_name` | 证书 DNS 名、SNI、票据和内层签名绑定的服务器名 |
| `tls_cert_file` / `tls_key_file` | PEM 证书链与私钥；由 `lc server` 加载 |
| `identity_file` | 服务器 Ed25519 私钥种子（base64，`0600`） |
| `clients` | `客户端ID -> base64 Ed25519 公钥` 允许列表；ID 必须匹配公钥 |
| `cover_upstream` | 可选绝对 `http(s)` URL；未通过认证的请求反代到此上游 |
| `dial_timeout_seconds` | 可选上游 TCP 拨号超时，默认 10 秒 |

`client.json`：

| 字段 | 含义 |
| --- | --- |
| `listen` | 本地 SOCKS5 监听地址，模板默认 `127.0.0.1:1080` |
| `lc_name` | 可选节点显示名；导入时可覆盖，不参与认证 |
| `lc_socks_username` / `lc_socks_password` | 可选本地 SOCKS5 凭据，省略保持无认证；必须成对、非空且各不超过 255 个 UTF-8 字节 |
| `lc_direct_targets` | 可选实验性本机 TCP 直连允许表，省略/空数组保持全部经中继；规则上限、严格语法、绕过中继的后果与不支持的情况见 [docs/DIRECT_RULES.md](docs/DIRECT_RULES.md) |
| `lc_direct_udp_targets` | 可选实验性 SOCKS5 UDP 直连允许表，独立于 TCP 表，省略/空数组保持全部经中继；逐数据报匹配、成功应答先后、失败、混用与分流边界见 [docs/DIRECT_RULES.md](docs/DIRECT_RULES.md) |
| `server_url` | 完整外网 URL，模板为 `https://<host>/lc/v1/stream` |
| `server_name` | TLS 校验与证书 SNI 使用的服务器名 |
| `server_public_key` | base64 Ed25519 公钥，固定服务器内层身份 |
| `client_id` | 客户端公钥 SHA-256 的前 16 字节的十六进制 |
| `client_private_key_file` | 客户端 Ed25519 私钥种子（base64，`0600`） |
| `ca_file` | 可选私有 CA PEM；不填时使用系统根证书 |

私有密钥文件是 Ed25519 的 32 字节种子经标准 base64 加换行，不是 PEM/PKCS#8。
`lc init` 同时生成两端配置，部署时请拆分文件；多客户端可通过管理脚本在
`server.json` 的 `clients` 注册各自公钥，或为每组身份运行一次 `init` 后合并允许
列表。一个进程只运行一个服务器或客户端实例；需要多实例时分别启动。

`transport` 的 `lc_traffic_profile` 可取 `legacy` 或 `browser`。新生成的两端
模板为 `browser`；必须成对使用支持认证 `CHAFF` 的新版端点。可调 `lc_jitter_ms`
（0..500）、`lc_chaff_burst`（0..16）、`lc_opening_padding`（0..8）；`browser`
的显式 0 表示采用档位默认值，不能用于单独关闭某项，需完整选择 `legacy`。
旧配置没有该字段时按 `legacy` 处理，不会突然发送旧端不认识的帧。旧客户端连接
新服务端时，服务端也不知其能力，因此当前**没有自动线协商**；两侧需使用匹配
档位。旧证书、固定握手长度和浏览器 TLS 指纹的局限没有因新档位消失。

## 设计和边界

- **外网**：真实 TLS 1.3；默认 HTTPS 使用 HTTP/2 双向 POST，`grpc` 在 HTTP/2
  数据流里用 5 字节消息头分帧，`ws` 使用 RFC 6455 二进制帧，`httpupgrade`
  使用 HTTP/1.1 Upgrade 后的原始双向字节流，`quic` 在 UDP 上以 QUIC 双向流承载
  LC-1；可选实验性 QUIC 包信封（legacy lc AEAD 或原生 Salamander 盐值 XOR 格式）另在 UDP 外包裹数据报，默认关闭。每条外层流只承载一条 LC-1 会话，
  其正文始终是长度前缀的 AES-256-GCM 记录。服务器一次只接受配置的一个载体，
  已有会话通常不被热切换强制中断；启用、关闭或更换 QUIC 包信封会关闭旧 QUIC
  会话，需用新 bundle 重连。
- **指纹**：`golang` 使用标准库；其余五个配置通过 uTLS 预设构造 ClientHello，
  并设置对应的浏览器 UA。ALPN、TLS 1.3 和内层证书/公钥校验仍强制；只改变
  ClientHello，不是完整浏览器自动化，也不伪装 HTTP 头部时序或证书链。
- **身份**：客户端在 TCP 载体上用短期 Ed25519 票据通过外网检查（QUIC 外层仅
  依赖其 TLS 1.3 证书认证，不使用该票据）；双方随后在已保护的外层双向流内做
  X25519 + 双方 Ed25519 签名握手，密钥确认后开始传输数据。客户端固定
  服务器公钥，服务器固定客户端公钥允许列表；不依赖 CA 来证明内层身份。
- **复用**：一条会话承载多个 TCP 流；每流独立 256 KiB 初始信用窗口，DATA 分块
  不超过 16 KiB，接收方按实际交付量归还信用。OPENED 仅在上游 TCP 已连接或 UDP
  已绑定后发送。
- **UDP**：每个 SOCKS UDP ASSOCIATE 对应一条尽力而为的 UDP 流；保留数据报边界，
  负载大时允许丢弃，不提供可靠性或重传。默认外层用 QUIC 时仍经 LC-1 记录在
  可靠流上承载，重传可能阻塞同会话其它流；`v2.25.0` 两端显式 opt-in 的 RFC 9221
  原生数据报只改变这个 UDP 关联的重传语义，不适用于 TCP。首个客户端数据报
  锁定对端 IP:端口，不支持 SOCKS FRAG。服务器使用通配 UDP 套接字，因此源地址
  随每个数据报传回。
- **回落**：无效票据、错误路径/方法使用 cover；未配置 `cover_upstream` 时只有
  简单首页与 404。配置后反向代理其他请求，并移除形如 `LC1 …` 的 Authorization，
  避免把票据转发给上游。默认首页只是占位，不是拟真网站。
- **状态**：票据防重放表位于单进程内存，重启或部署多实例会失去跨实例防重放；
  票据有效期只有 ±90 秒且还受 TLS 保护。
- **不是现成抗审查产品的替代品**：可配置 uTLS ClientHello、五种代理传输外形、
  可选的每记录随机额外分桶和空闲 `CHAFF`，以及实验性 QUIC 包信封；但没有
  REALITY 式的真实目标站点借用、完整 Hysteria2 协议、拥塞调优或多层混淆协议。
  `v2.29.0` 只增加了上游 Salamander 数据报掩码的同格式构造，不是可直接连接
  Hysteria2 节点的整套实现；
  没有自适应或恒定速率整形、
  全链路填充或完整浏览器握手模拟。记录填充与空闲 CHAFF 只提供有限的粗粒度
  掩护，首次握手、活跃突发与长期流量模式仍可观察；它们在新模板中开启、可显著
  增加带宽消耗，且未经过流量拟合。主动探测、流量分类与抗封锁有效性未做外部实测，不能从这些选项推导出
  匿名性、不可检测性或对 GFW 的有效性。

完整帧格式见 [docs/PROTOCOL.md](docs/PROTOCOL.md)，与 AnyTLS/REALITY、QUIC 系
协议及流量形态的对比研究见 [docs/RESEARCH.md](docs/RESEARCH.md)。

## 开发与 CI/CD

仓库需要 Go 1.24.x。自 `v2.3.0` 起外层使用 uTLS 与 `x/net/http2`，依赖版本以
[go.mod](go.mod) 与 [go.sum](go.sum) 为准；`go.mod` 中的间接依赖由它们引入。

```sh
go vet ./...
go test -count=1 -timeout=180s ./...
go test -race -count=1 -timeout=300s ./...
go build -trimpath -o lc ./cmd/lc
```

本仓库的日常验证由三条 GitHub Actions 工作流完成：

1. **Test**（`test.yml`）：构建内嵌 Web 控制台并执行 TypeScript 类型检查与 Vite
   构建；Ubuntu amd64 原生运行 `go vet` 和全部单元/回环集成测试；另一作业执行
   gofmt、`-race`、安装/部署/打包脚本的 shell 语法检查以及 Playwright 测试文件的
   `node --check`。测试覆盖真实 TLS 1.3 上的五种载体、六种指纹、SOCKS5 TCP/UDP、
   记录加长与 CHAFF、面板持久化和传输设置，以及 Webhook 出站防护、重试、凭证
   不回显和生命周期事件。访问策略测试覆盖未来/过去/清除到期、参数与存储校验、
   并发名额预约和回收、到期实时撤销、降限时撤销较新会话、延期与恢复上限，以及
   真实回环中继对已传输数据的主动断开；计量测试覆盖各传输的成功读写、拒绝
   准入不计、并发完成与快照、热禁用、重启归零及非默认端口 bundle。记录层
   微基准仅作回归观测，不是吞吐或抗审查证明。
2. **Build**（`build.yml`）：在 push 到 `main`、推送标签或手动触发时，逐一交叉编译
   17 个 GOOS/GOARCH 组合并上传 `release-<goos>-<goarch>` 构建产物。13 个 Linux
   目标（`amd64`、`arm64`、`386`、`arm`、`loong64`、`mips`、`mipsle`、`mips64`、
   `mips64le`、`ppc64`、`ppc64le`、`riscv64`、`s390x`）使用 `CGO_ENABLED=0`；
   4 个 Android 目标（`arm64`、`arm`、`amd64`、`386`）使用 NDK clang、
   `CGO_ENABLED=1` 与 API 24 生成 PIE。Android 只编译及做静态产物校验，**不运行**
   交叉二进制；源码也不生成 Windows 或 macOS 版本。普通分支构建的版本为
   `v0.0.0-edge.<run_number>`，不会发布 Release。
3. **Acceptance and Release**（`acceptance.yml`）：由成功完成的 Build 运行触发，
   锁定同一提交；同时等待该提交的独立 Test 成功。staging 作业校验 Build 的
   34 个二进制并打包为 17 个 `.tar.gz`、17 个独立 `.sha256` 和 `SHA256SUMS`。
   `browser-e2e` 在 Ubuntu 24.04 上通过安装器部署**默认** `/etc/lc`、`/etc/systemd/system/lc.service`
   和 `127.0.0.1:2095`，用真实 Chromium 验收管理员初始化、客户端生命周期、
   ZIP bundle、安全头、客户端访问策略表单与刷新/轮换后保留、传输设置持久化、
   通知开关与只写 URL 的刷新持久化、退出/错误密码及前端异常监控。它还解包
   面板下载的最新 bundle，用已安装的 `/usr/local/bin/lc` 经本机 gRPC 向临时
   TCP 回声服务发送并核对 32787 字节，检查有效载荷、认证记录、开销的 API
   等式和概览/客户端页面；测试后停止客户端、关闭回声服务并清理。浏览器场景
   不会向外部 Webhook 投递真实事件。该证据限定为默认安装、gRPC 与回环 TCP，
   不把浏览器或这一次回声当成其他传输、真实公网吞吐或抗审查的证明。
   同阶段另有 `rootless-e2e`：以 Ubuntu runner 的普通非 root 用户、仅传版本与
   本地产物地址安装 staging 归档，断言无系统级文件、文件权限、rootless
   profile/版本、TCP+QUIC 服务启动、未登录 401、`lc-user` 停止/启动/卸载，
   并用真实 Chromium 跑管理员初始化、客户端生命周期、传输切换、非默认
   `:8443` bundle、真实客户端流量计量与通知界面；
   systemd-user 可用时验证其 hardening，否则验证无特权的背景模式。它证明的是
   GitHub runner 用户态，不等于每台桌面发行版或 Android 都实测过。
4. 只有 `v*` 标签且 staging、两种浏览器验收均成功，`publish` 才创建或更新 Release，
   发布 17 个归档、17 个独立校验文件和 `SHA256SUMS`，并提供 `install.sh` 源码
   附件（不混入用户的校验清单）。随后 `published-install` 与
   `published-rootless` 分别从公网 Release 下载指定标签的正式资产：前者经
   `deploy.sh` 安装并验证隔离的 root-assisted systemd 服务，后者以普通用户经
   `deploy-rootless.sh` 下载、校验、启动并验证 rootless profile/版本/认证边界，
   最后卸载并检查清理。它们只在 Ubuntu 24.04 runner 上真实运行 Linux amd64；
   其余 Linux 架构与 Android 只编译、归档和静态校验。

构建时向 `lc` 与 `lcd` 注入版本、提交与构建时间。Android 的安装器只解压并核对
内嵌版本和 ELF/Go 构建信息，不执行 ARM/MIPS 等目标程序；实际的 Android 运行
验证仍需在对应设备或 Termux 环境完成。

```sh
git tag v2.10.0
git push origin v2.10.0
```

## 许可证

[MIT](LICENSE)
