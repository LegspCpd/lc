# lc 下一阶段清单：已实现、实验边界与未实现项

最新实验增量是 `v2.53.0`：为 `v2.52.0` 的命名 `admin`/`viewer` 可选 TOTP 增加
一次性恢复码。确认启用时由 CSPRNG 生成 10 枚互不相同的 10 位 Crockford 风格
Base32 恢复码（字母表 `ABCDEFGHJKMNPQRSTVWXYZ0123456789`，显示为
`XXXXX-XXXXX`），只在 `POST /api/operators/{id}/totp/confirm` 的
`recovery_codes` 中明文返回一次；每枚仅以 16 字节随机盐的 HMAC-SHA256 摘要
存入 `panel.json` 的 `totp_recovery_hashes`，盐存入 `totp_recovery_salt`，
不保存明文。启用后 `POST /api/auth/login` 先校验口令，可在原 `totp` 字段之外
附带 `recovery_code`；去除首尾空白后非空时优先走恢复码路径，输入不区分大小写，
接受连字符、无连字符或空格/制表符分隔。匹配成功先在创建会话前原子落盘移除该枚
摘要，同一码重放、已作废旧码、畸形或未知码返回
`401 {"error":"invalid recovery code","code":"invalid_recovery_code"}`，落盘失败
返回 `500 {"error":"could not save two-factor state"}` 且不建会话、不消耗该码；
状态落盘后若会话或登录结果审计失败不回滚。管理员可经
`POST /api/operators/{id}/totp/recovery-codes` 重新生成整套恢复码并再次取得
仅返回一次的明文 `recovery_codes`；旧未使用码立即失效，验证器密钥、已用步与
当前会话保持不变，未启用返回 `409`。账户列表仅增加 `totp_recovery_remaining`
剩余数量；`DELETE …/totp` 关闭 TOTP 时一并清除恢复码盐与摘要。错误或重用的
恢复码计入 `v2.51.0` 默认关闭的可选节流，锁定请求不消耗码；确认启用与重新生成
仅在响应中一次性返回明文，审计仅记元数据，新增
`operator.totp_recovery_regenerate`，绝不含明文恢复码、盐、摘要、密钥或动态码。
恢复码不绕过口令，也不适用于未启用 TOTP 的命名账户或内置主管理员；没有新启动
参数或环境变量，RBAC 矩阵、客户端、LC-1、传输、bundle 与数据面均不变。它是
可选 TOTP 的备用第二因子，不是无需管理员的自助找回、强制 MFA、防钓鱼认证或对
主管理员口令/主机的保护。详见
[DASHBOARD.md](DASHBOARD.md#命名运维账户可选totpv2520实验性)、
[RBAC.md](RBAC.md) 与 [RELEASE_v2.53.0.md](RELEASE_v2.53.0.md)。

此前实验增量是 `v2.52.0`：为命名 `admin`/`viewer` 运维账户增加默认关闭、可选
的 RFC 6238 TOTP 第二登录因子（HMAC-SHA1、6 位、30 秒周期，接受 ±1 步）。
内置主管理员仍只使用口令，不参与登记或动态码校验；未启用的命名账户登录
行为不变。管理员可经 `POST /api/operators/{id}/totp` 为未启用账户生成待确认
20 字节随机 Base32 密钥并一次性返回密钥文本与 `otpauth://` URI（不生成二维码），
以 `POST …/totp/confirm` 的 6 位动态码确认启用（确认不消耗该码）；启用时
撤销该账户全部会话。`DELETE …/totp` 关闭 TOTP、清除密钥与已用步并撤销会话；
未启用（含仅待确认）返回 `409`，待确认密钥不改变登录或撤销会话。启用后
`POST /api/auth/login` 先校验口令，口令正确且已启用时才要求可选的
`totp` 字段：缺失返回 `401 {"error":"verification code required","code":"totp_required"}`，
格式错误、校验失败或重放返回
`401 {"error":"invalid verification code","code":"invalid_totp"}`；口令错误仍为
通用 `invalid credentials`，不泄露是否启用。登录成功先原子持久化每账户最高
已接受时间步再创建会话，重复或更旧步被拒且重启后仍有效；校验通过但落盘失败
返回 `500` 不建会话，已用步落盘后若会话/登录审计失败不回滚该步。缺失、错误、
重放计入 `v2.51.0` 默认关闭的可选节流，锁定请求不消耗码。开始/确认/关闭分别
记 `operator.totp_begin`、`operator.totp_confirm`、`operator.totp_disable`
元数据审计，绝不含密钥、URI 或动态码。TOTP 密钥明文随权限 `0600` 的
`panel.json` 保存（无独立加密），旧版 `lcd` 会按仅口令接受已启用账户并在下次
保存时丢弃字段；无新启动参数或环境变量，RBAC 矩阵、客户端、LC-1、传输、
bundle 与数据面均不变。它是命名运维账户的可选第二因子，不是强制 MFA、
恢复码、WebAuthn、短信/邮件验证码、OIDC 或防钓鱼认证；持有管理员会话者可
登记或关闭任意命名账户，内置主管理员口令始终可绕过，因此不防御主管理员
口令泄露、管理员会话被盗、主机被控或离线读取 `panel.json`，也不保护 LC-1
客户端。详见 [DASHBOARD.md](DASHBOARD.md#命名运维账户可选totpv2520实验性)、
[RBAC.md](RBAC.md) 与 [RELEASE_v2.52.0.md](RELEASE_v2.52.0.md)。

此前实验增量是 `v2.51.0`：为内嵌面板的 `POST /api/auth/login` 增加默认关闭的
可选每账户连续登录失败节流。显式设置 `-login-throttle-failures N`（环境
`LC_LOGIN_THROTTLE_FAILURES`，`0` 关闭、`1..100` 开启）与
`-login-throttle-seconds S`（环境 `LC_LOGIN_THROTTLE_SECONDS`，默认 `300`，
开启时 `1..86400`）后，同一账户键连续失败达到阈值的那次在完成本次校验与
约 180 ms 延迟后返回 `429` 与向上取整的整数 `Retry-After` 秒；随后固定
锁定窗口内的请求直接返回同样的 `429`，不运行 Argon2id/占位 KDF、不等待
约 180 ms、不建会话，即使口令正确也拒绝；阈值以内的失败仍为 `401`。
内置主管理员、命名账户（去首尾空白、大小写不敏感）、未知但合法的
名称与非法/超长名称的共享桶各自计数；完整成功后清除该键，凭据正确但会话或
登录结果落盘失败返回 `500` 不重置。表只在进程内存、最多 1024 键，空闲超过
锁定窗口即过期，满时先清过期再淘汰最久未失败项；重启清空、不持久化、不按
来源 IP 计数，也不防分布式猜测或对已知账户名的临时锁定拒绝服务。`429`
尽力记入 `v2.50.0` 登录结果环（`outcome: "failure"`、`status: 429`），登录页
单独显示 `loginThrottled` 文案。默认关闭时认证、RBAC、会话、客户端、LC-1、
传输与配置默认值均不变；细节与边界见
[DASHBOARD.md](DASHBOARD.md#管理员登录失败节流v2510实验性)、
[RBAC.md](RBAC.md) 与 [RELEASE_v2.51.0.md](RELEASE_v2.51.0.md)。

此前维护补丁是 `v2.50.1`：修复 `v2.50.0` 正式验收暴露的发布归档成员上限
问题。`v2.50.0` 公开的 Linux amd64 归档包含 65 个 tar 成员（其中历史发布
说明占 42 个），而该版自更新器仍只接受 64 项，真实安装冒烟在强制自更新时
报 `release archive has too many entries`，因此该版虽有公开 Release 资产，
却未通过完整验收，其标签与资产保留为不可变历史。`v2.50.1` 把读取上限提高到
512 项，以容纳运维文档增长，并新增恰好 512 项可提取、513 项被拒绝的 Linux
单测；归档与未压缩总量、单二进制等原有限额不变。`scripts/package-release.sh`
只装入非 `RELEASE_*` 的运维手册和与当前版本号精确对应的发布说明，并硬性
拒绝成员超过 64 项的新归档，使仍使用旧上限的安装也能升级。它不改变认证、
登录审计、RBAC、客户端、LC-1 线协议、配置或面板行为，证据见
[RELEASE_v2.50.1.md](RELEASE_v2.50.1.md)。

此前实验增量是 `v2.50.0`：为面板管理员登录结果增加独立的实验性有界审计环
与只读仪表盘区块。内置主管理员及命名 `admin`/`viewer` 的 `POST
/api/auth/login` 成功或失败都会记入最近至多 128 条元数据：UTC 时间、
`success`/`failure`、尝试的规范显示名、命名成功时的内部 `operator` 与
`role`、固定方法与路径、原状态码；不含口令、验证器、Cookie、票证、请求体、
来源 IP 或 User-Agent。失败尝试名去除首尾空白、限制 64 个 Unicode 字符并
把控制字符替换为空格，空名回退 `(unnamed account)`；失败记录不暴露账户
是否存在。该环与原 256 条操作变更日志各自计数、容量与截尾，均存于
`panel.json` 但互不共享事务；旧文件兼容并保留高水位。成功会话在审计写盘
失败时立即撤销并返回 `500` 而不写 Cookie；失败路径的附记尽力而为，不改变
原 `401`。`GET /api/auth-audit` 仅管理员可读，`viewer` 返回 `403`；
登录结果可被匿名失败尝试填满或由主机管理员改写，不提供限速、锁定、MFA、
告警、防篡改、完整账号历史或业务事务回滚。面板“操作审计”页新增只读的
“管理员登录结果”区块，沿用刷新与可见时轮询，不新增写/清空/导出控件；
认证、RBAC 判定、客户端、LC-1 线协议、配置默认值及数据面均不变。详见
[DASHBOARD.md](DASHBOARD.md#管理员登录结果审计v2500实验性)、
[RBAC.md](RBAC.md) 与 [RELEASE_v2.50.0.md](RELEASE_v2.50.0.md)。

此前实验增量是 `v2.49.0`：把既有的 `browser` 记录层整形档与五个参数接入 Web
控制台“传输与指纹”卡的“流量整形”字段组。管理员可在 Legacy 与 Browser 间
选择：Legacy 保留 `padding_blocks` 0..64 与 `idle_cover_ms` 0 或 100..60000 的
原解释，三个仅 Browser 的字段只读归零；Browser 的五项必须为非零整数
1..64、100..60000、1..500、1..16、1..8，选择该档时界面把零值预览为后端默认
归一化结果 12/1800/4/3/3 并保留已填非零值，单字段填 0 会明确报错而不是关闭。
保存沿用 `PUT /api/transport` 的原子校验、持久化、热应用、审计与 bundle 回显，
重启恢复；不改线协议、字段名、默认值、旧客户端兼容或既有会话，只对之后建立
的新会话生效，不新增抗分析算法或真实浏览器拟合结论。详见
[TRANSPORTS.md](TRANSPORTS.md#31-当前-main浏览器启发式档与兼容)、
[DASHBOARD.md](DASHBOARD.md) 与 [RELEASE_v2.49.0.md](RELEASE_v2.49.0.md)。

再早的实验增量是 `v2.48.0`：为离线诊断 `lc traffic-report` 与 `lc traffic-compare`
的文件输入增加实验性单层 gzip 透明读取。文件头两字节为 `1f 8b` 时流式解压，
再交给 `v2.47.0` 的 classic pcap/pcapng 解析器，按内容而非扩展名识别；gzip
头部元数据忽略，串联 member 视为同一条解压字节流，名为 `.gz` 的未压缩文件
仍按原格式读取。解压字节预算固定为 4 GiB（恰好用完且校验有效允许，再多一个
字节即报错）；无效 gzip 头、损坏校验、截断、尾随垃圾、空载荷或解压后不是受
支持捕获均非零报错且不输出部分报告。两个命令的每侧可独立混用 raw/gzip；
不新增抓包、解密、联网、配置或线协议行为，JSON schema、统计口径与记录/流
限额不变，也不提供通用沙箱、加密或抗探测保证。详见
[TRAFFIC_REPORT.md](TRAFFIC_REPORT.md#gzip-压缩输入v2480实验性) 与
[RELEASE_v2.48.0.md](RELEASE_v2.48.0.md)。

更早的 `v2.47.0`：为离线诊断 `lc traffic-report` 与 `lc traffic-compare`
增加实验性的 pcapng 只读输入支持。解析器按文件起始 magic 识别格式，保留
classic pcap 路径、两个 JSON schema 与统计口径；支持 Section Header、
Interface Description、Enhanced Packet 与旧 Packet Block，按 section 字节序、
接口 link type、`if_tsresol` / `if_tsoffset` 解析，跳过未知块并拒绝无时间戳
的 Simple Packet Block。块长与单包长度有界，非法 magic/主版本、未知接口、
选项长度错误、溢出、负时间戳、截断与超限均非零报错且不输出部分报告；不新增
抓包、解密、联网、配置或线协议行为，也不校正跨接口或跨 section 时钟域。
详见 [TRAFFIC_REPORT.md](TRAFFIC_REPORT.md#pcapng-输入v2470实验性) 与
[RELEASE_v2.47.0.md](RELEASE_v2.47.0.md)。

更早的 `v2.46.0`：把 `v2.45.0` 的单擦除异或校验
`transport.lc_quic_datagram_fec` 接入 Web 控制台与客户端 bundle。
“外层传输与 TLS 指纹”卡在固定长度填充复选框之后新增默认未勾选的
“单擦除异或校验帧 · 实验性”复选框，仅在 `quic` 载体、原生数据报启用且
`lc_quic_datagram_fragment_size` 非零时可用；它不要求 `134` 字节填充
下限，也不要求同时启用填充、冗余或发送前延迟。阈值改为 `0`、关闭原生
数据报或切换非 QUIC 载体时清除该草稿，恢复合法阈值不会自动恢复旧选择。
保存沿用受保护的 `PUT /api/transport`、`panel.json`、`server.json` 与
bundle 下发，不新增端点、文件、配置版本或线格式；会话建立时固定快照，
修改后须新建连接或重新下载 bundle。它仍是单擦除实验帧，不提供通用纠删码、
自动协商、确认、重传或性能保证；旧版严格配置解析会拒绝未知字段，回退前
须关闭并协调重启。详见
[TRANSPORTS.md](TRANSPORTS.md#实验性原生-quic-数据报分片v2300)、
[PROTOCOL.md](PROTOCOL.md#74-原生-quic-数据报的单擦除异或校验v2450实验性) 与
[RELEASE_v2.46.0.md](RELEASE_v2.46.0.md)。

`v2.45.0` 的实验增量是：在默认关闭的实验性原生 QUIC 数据报分片上增加
可选单擦除异或校验帧 `LC1E`。`transport.lc_quic_datagram_fec: true`
仅允许用于 `quic` 且已启用原生数据报和非零
`lc_quic_datagram_fragment_size`；两端各自启用，发送端在全部
数据片及其冗余副本之后发送一帧，接收端仍须自行启用才会识别。它可在一帧
覆盖仍在五秒寿命和容量窗口内、恰好缺一个数据片的消息中补回载荷，再走原有
完整性/认证和重组；没有通用纠删码、自动协商、确认、重传或到达率保证，
校验帧本身也占发送量。该版当时没有面板控件或默认 bundle 字段，面板重存传输
设置会清零该档；`v2.46.0` 起已接入面板与 bundle；不是新加密层或标准 FEC
互操作承诺。详见
[TRANSPORTS.md](TRANSPORTS.md#实验性原生-quic-数据报分片v2300)、
[PROTOCOL.md](PROTOCOL.md#74-原生-quic-数据报的单擦除异或校验v2450实验性) 与
[RELEASE_v2.45.0.md](RELEASE_v2.45.0.md)。

此前实验增量是 `v2.44.0`：为 `v2.43.0` 的可选内层混合握手增加默认关闭的
独立 ML-DSA-65 双向身份认证。服务端以 `lc_mldsa_identity_file` 指定自己的
ML-DSA-65 seed，以 `lc_mldsa_clients` 把每个已允许的 Ed25519 客户端 ID
固定到独立公钥；客户端以 `lc_mldsa_private_key_file` 与
`lc_server_mldsa_public_key` 成对配置。双方仍须显式开启
`transport.lc_inner_hybrid_pq`；至少一端开启身份材料或只配一半均拒绝启动。
配置齐全后，新会话走自有 `LCMH` v3/套件 3 握手，在临时 X25519 与
ML-KEM-768 密钥封装之外，双方既验证原 Ed25519，也验证独立 ML-DSA-65 签名。
没有标准握手试跑或自动降级。`lc mldsa-keygen -out NEW_FILE` 仅生成独占
`0600` seed 文件并打印公钥，不自动改配置；面板不管理这些密钥，现有客户端
bundle 也不下发它们。ML-DSA-65 是为身份签名新增的实验性后量子算法，但
整个协议仍是自有混合格式，未做正式证明、独立互操作或密码学审计；后量子
证书、对全部字段的完整后量子保证等仍未实现。详见
[TRANSPORTS.md](TRANSPORTS.md#23-独立-ml-dsa-65-内层身份v2440实验性)、
[PROTOCOL.md](PROTOCOL.md#34-可选独立-ml-dsa-65-身份认证v2440实验性) 与
[RELEASE_v2.44.0.md](RELEASE_v2.44.0.md)。

此前实验增量是 `v2.43.0`：在 `transport` 增加默认关闭的独立布尔字段
`lc_inner_hybrid_pq`。客户端与服务端都显式启用时，新 LC-1 会话用固定长度
`LCQH` 握手，把临时 X25519 共享秘密与临时 ML-KEM-768 封装的共享秘密共同
作为 HKDF 输入，记录仍用双方派生的 AES-256-GCM 密钥。长期身份仍为 Ed25519，
认证签名、外层证书/密钥交换与记录算法没有被统一替换成后量子算法；可与
任意载体、TLS 指纹及外层混合策略独立组合。没有经典握手试跑或自动回退，
开关错配只拒绝新连接，不主动关闭已有已认证会话；客户端更新配置并重启，
旧端拒绝未知字段。ML-DSA-65、后量子证书/身份签名、形式化证明或独立审计
均未交付，不能将本增量表述为完整后量子安全。详见
[TRANSPORTS.md](TRANSPORTS.md#22-lc-1-内层混合后量子握手v2430实验性)、
[PROTOCOL.md](PROTOCOL.md#33-可选内层混合后量子握手v2430实验性) 与
[RELEASE_v2.43.0.md](RELEASE_v2.43.0.md)。

此前实验增量是 `v2.42.0`：在 `transport` 增加默认关闭的布尔字段
`lc_tls_hybrid_pq`。仅 `fingerprint: "golang"` 可启用；启用端将标准 Go TLS
的新握手固定为 TLS 1.3、唯一密钥交换组 `X25519MLKEM768`（Go 标准库的
X25519 + ML-KEM-768 混合组），并禁用会话票据，覆盖 `https`、`grpc`、`ws`、
`httpupgrade` 与 `quic` 五种载体。它只加强外层握手的密钥交换；证书签名
认证仍为经典算法；当时 LC-1 内层仍是 X25519+Ed25519（`v2.43.0` 起另有
独立可选的内层混合握手），ML-DSA-65、后量子证书/签名尚未实现。
该外层策略本身不添加内层能力协商或自动回退；只接受该混合组，
只提供经典组或其它不兼容组的对端会失败，Go 自身可能默认提供该组，故不能
凭握手成功判断对端显式启用。只约束新建 TLS/QUIC 握手，不断已有连接，客户端
须更新 bundle 并重启。默认省略保持旧行为，旧端拒绝含未知字段的严格配置。
详见 [TRANSPORTS.md](TRANSPORTS.md#21-外层-tls-混合后量子密钥交换v2420实验性)
与 [RELEASE_v2.42.0.md](RELEASE_v2.42.0.md)。

最新实验增量是 `v2.41.0`：为独立客户端增加默认关闭、与 TCP 表独立的
SOCKS5 UDP 直连允许表 `lc_direct_udp_targets`。它沿用目标规则语法与上限，
但由 SOCKS5 UDP ASSOCIATE 的首个合法来源发起，按每条数据报的目标逐包选择直连或
原中继路径。本地应答先于远端拨号；直连目标使用各自连接目标的 UDP 套接字，
单关联最多 64 个，不经 LC 会话、原生 QUIC 优化、中继加密/计量/配额/限速
或服务端访问控制。未命中惰性取得原中继流，可与直连混用；失败只丢包、
不回退，中继流出错会终止整份关联。省略保持全中继，不提供可靠交付、TUN、
全局分流、NAT 保活或抗探测保证，仍是实验工具而非完整 LC-UDP 套件。
逐包语义、退出与测试边界见
[DIRECT_RULES.md](DIRECT_RULES.md#socks5-udp-配置与规则v2410)。

此前实验增量是 `v2.40.0`：为独立客户端增加默认关闭的本机 TCP 直连允许表
`lc_direct_targets`（最多 64 条、每条至多 512 字节）。只对已提交的 SOCKS5
CONNECT 目标按规范化精确域名、严格子域、字面 IPv4/IPv6 或字面 CIDR 与端口
匹配，不在匹配时解析 DNS、不处理 UDP、不自动包含私有网段或 localhost。
命中后直接拨号，不获取或回退 LC 会话、不开中继流、不计中继配额/速率/流量，
并以本机出口暴露目标与本地 DNS；客户端关闭或上下文取消会中断桥接。省略
字段保持旧行为，服务端、线协议、链接、面板和默认模板不变。`lc fleet` 在
读取目标前已选择并探测节点，命中只省去后续流而不绕过选择、共享认证或离线
限制。不是 TUN、系统规则或抗审查隐身功能；旧二进制会拒绝含新字段的配置。
语法、失败语义、验证范围和安全边界见
[DIRECT_RULES.md](DIRECT_RULES.md)。

此前实验增量是 `v2.39.0`：为 lc 私有订阅包增加显式前台
`lc subscription follow -url HTTPS_URL -dir MANAGED_DIR [-interval 5m]`。
首次立即拉取，此后在每次拉取与落盘都完成后等待 `30s..24h`（默认 5 分钟）；
失败报告后继续，保留最后成功版本，不缓存、不协商版本。只操作已有有效
`.lc-subscription-refresh.json` 标记的受管目录（首次由命令创建），拒绝收养
手工/普通导入目录；原始包 SHA-256 与 listen 不变时不写盘，变化时整份暂存
后以两次重命名替换并尽力清理旧副本。两次重命名间可能目标暂缺，异常/回滚
失败可留有恢复目录；整份替换丢弃受管目录内手改，旧节点不被撤销，运行中
`lc fleet` 不会热加载，命令也不是后台服务、第三方订阅协议或原子掉电事务。
详见 [SUBSCRIPTIONS.md](SUBSCRIPTIONS.md#实验性受管定时刷新v2390)。

此前实验增量是 `v2.38.0`：为 `lc probe` 增加默认关闭、仅显式启用的
`-save-ranked NEW_FILE` 候选导出。它只能与 `-rank` 同用且不能选单个
`-node`；探测与 stdout 报告先按原规则完成，只有全部启用节点成功才另写
排他创建的 `0600` 新文件。启用节点按报告顺序排列，禁用节点保持原相对次序
置于其后，不改源 `fleet.json`、子配置、策略、SOCKS 凭据、服务端或运行中
实例。输出目录不同时把相对子配置写成源目录下的绝对路径；已有路径/符号
链接拒绝覆盖，失败尝试清理新文件，候选最多 1 MiB，非掉电事务且可能含明文
本地凭据。`round-robin` 仍轮转且不会被改成 `priority`，候选不会热加载或
自动切换；这是人工审阅材料，不是测速或长期质量结论。详见
[PROBE.md](PROBE.md#导出排序后的候选配置v2380实验性)。

此前实验增量是 `v2.37.0`：为原生 QUIC 数据报增加默认关闭的发送端本地
随机发送前延迟 `lc_quic_datagram_jitter_ms`（整数 `0..500` 毫秒，默认
`0`）。非零要求 `quic` 载体和原生数据报已启用，不要求分片、冗余或填充。
每条出站原生消息用系统 CSPRNG 抽取一次 `[0, 上限]` 纳秒级时长，在首个
数据报发送前等待；该消息的所有分片、冗余副本和填充共享这次等待，后续
消息独立抽样。会话关闭会取消等待且不发送，CSPRNG 读取失败则按既有辅助
函数返回零、不延迟。它不协商、不改帧格式或计量、不要求接收端同值，
可能增加延迟，不调度外层 QUIC 包、ACK 或可靠流，也不提供吞吐、抗丢包
或抗流量分析保证；旧版解析配置会拒绝非零新字段，回退前须先清零。
详见 [PROTOCOL.md](PROTOCOL.md#73-原生-quic-数据报的发送前随机延迟v2370实验性)
与 [TRANSPORTS.md](TRANSPORTS.md#实验性原生-quic-数据报分片v2300)。

此前实验增量是 `v2.36.0`：为原生 QUIC 数据报增加默认关闭的确定性固定长度
填充 `lc_quic_datagram_padding`。它要求 QUIC 原生数据报及 `134..1200`
字节分片上限已启用，把每个出站 `LC1D`/`LC1F` 封入六字节头的 `LC1P`，再
零填充到恰好等于该上限；冗余副本也逐份填充。六字节头占用同一额度，故未
分片阈值为 `F-6`。启用端才接受 `LC1P`，但仍接受普通 `LC1D`/`LC1F`；
禁用端丢弃 `LC1P`。它不加密、不随机化、不隐藏外层 QUIC/ACK、可靠流、
方向、时序、包数或丢包重传，不是抗流量分析保证，也不是 Gecko 或 Brutal。
详见 [PROTOCOL.md](PROTOCOL.md#71-原生-quic-数据报的应用层分片v2300实验性)
与 [TRANSPORTS.md](TRANSPORTS.md#实验性原生-quic-数据报分片v2300)。

此前实验增量是 `v2.35.0`：为原生 QUIC 数据报的 `LC1F` 应用层分片增加默认
关闭的发送冗余，`lc_quic_datagram_fragment_redundancy` 在启用原生数据报与
合法分片阈值时可为每片额外发一或两份相邻副本；未分片消息仍一份，默认零
保持旧行为。接收端以五秒、至多 256 个消息号的近期完成窗口忽略乱序副本，
避免完成后再次交付或留下残余未完成项；过期或淘汰后并非永久去重，不保证
恰好一次。副本增加记录流量和拥塞负担，没有确认、重传、FEC、自适应或
真实网络性能保证，也不改变线格式或成为 Gecko 互操作。

此前实验增量是 `v2.34.0`：外发生命周期 Webhook 在目标、签名密钥或启用状态
改变时取消旧代在途请求与退避重试；旧代排队项也一并取消，尚未结束的旧任务各计
一次 `dropped`。配置提交后才返回的旧调用结果不写入 `delivered`、`failed` 或
`last_error`，已在线性化边界前完成的结果不撤回。新增 Go `TryEmit` 区分禁用、
队列满和关闭，默认 HTTP、签名和通知事件不变。只给 Go 调用者提供入队结果，
不代表远端送达回执或可靠队列。
详见 [DASHBOARD.md](DASHBOARD.md#生命周期-webhookv280v2310-可选-hmac-sha256-签名)。

此前实验增量是 `v2.33.0`：`lc probe -rank` 默认关闭，显式启用后仅重排
本次诊断报告。单轮按包含握手的 `latency_ms`、多轮按取整样本的
`rtt_median_ms` 升序排列成功节点；失败节点置后，同分与失败均保留配置相对
顺序。JSON 仅在启用时追加顶层 `ranked_by`，不改变测量、退出码、服务端、
线协议或默认报告形状；不写回 fleet，不自动切换，也不是长期质量评分。
详见 [PROBE.md](PROBE.md)。

此前实验增量 `v2.32.0`：`lc probe -samples N` 默认 `1`、允许 `1..10`，
在同一条新取得的已认证临时 LC-1 会话上顺序发新的随机 `PING` 并核对加密
`PONG`，多轮报告逐次控制往返 `rtt_ms` 及最小、中位、最大毫秒数。`latency_ms`
仍是拨号、握手到首个回复的总耗时；采样不测吞吐、丢包或数据面，不自动改动
fleet 路由，任一采样失败则不输出部分结果。协议和服务端不变，默认单轮报告
形状不变，多轮为 `lc.probe.v1` 的可选字段扩展；见 [PROBE.md](PROBE.md)。

此前实验增量 `v2.31.0`：外发生命周期 Webhook 增加默认关闭、只写保存的
可选 HMAC-SHA256 请求签名，每次投递尝试带 Unix 秒时间戳与 `v1=` 小写摘要，
摘要覆盖时间戳 ASCII、一个句点及原始 JSON 请求体。不含自动重放保护、密钥
发现、独立加密或零丢失保证；未配置密钥的线上请求和默认行为不变。

此前实验增量 `v2.30.0`：在默认关闭的原生 QUIC 数据报中增加同样默认关闭、
由 `lc_quic_datagram_fragment_size` 控制的应用层 `LC1F` 分片/有界重组，
让较大的 SOCKS5 UDP 业务报文可经多个独立 RFC 9221 数据报发送。它仍是不可靠
投递、无重传或拥塞算法，分片格式为 lc 自有，不是 Gecko 互操作、Brutal 或
完整 LC-UDP 套件；默认线上不变。

此前实验增量 `v2.29.0`：在默认关闭的可选 QUIC 包信封中保留 `v2.13.0` 的
lc 自有 AEAD `salamander` 档，并增加采用上游 Salamander 盐值 XOR 数据报格式的
`salamander-native` 档（8 字节随机盐、BLAKE2b-256(PSK || salt) 循环掩码、无标签
或填充）。它是外层包格式增量，不是完整 Hysteria2 协议、原生对端端到端互通、
Brutal、Gecko 或抗流量分析证明；见 [TRANSPORTS.md](TRANSPORTS.md#实验性可选的-quic-包信封v2130)。

历史状态基线：`v2.20.0` 的增量是在既有的默认关闭
**可选 HTTPS 管理面板入口**上增加同样默认关闭的**客户端证书 mTLS**。
只有显式设置 `LC_PANEL_TLS_LISTEN` 与该 HTTPS listener 专属的
`LC_PANEL_TLS_CLIENT_CA`，直接访问该 HTTPS 端口的握手才要求由显式 CA 信任包
验证、用途为客户端认证的有效证书；不提供客户端私钥、不合并系统公共根，
也不把证书认证映射成某个管理员身份。默认回环明文入口、LC-1 中继和客户端
bundle 不变，回环明文端口仍须靠主机访问控制保护。它没有证书自动签发/续期/轮换、
CRL/OCSP、热重载、自动跳转、多管理员/RBAC 或自动防火墙配置，不是完整远程
访问网关。`v2.19.0` 的基础 HTTPS 入口、两档真实浏览器验收及公开产物证据见
[RELEASE_v2.19.0.md](RELEASE_v2.19.0.md)，`v2.20.0` 的配置、OpenSSL 示例与
验证边界见 [PANEL_MTLS.md](PANEL_MTLS.md)。
`v2.18.0` 的实验增量是 `lc probe`：按 fleet 配置对启用节点取得真实 LC-1
会话，以认证 `PING`/`PONG` 在准入后确认双向存活，输出人类可读或稳定 JSON；
它不测外部网站、带宽或纯 RTT，不是完整故障转移或生产监控。`v2.17.0` 的增量
为仅面向 lc 的离线多节点密钥包，不表示在线订阅、第三方协议兼容或完成优先级 3；
`v2.16.0` 是只读 classic pcap 的离线流量元数据报告（`v2.47.0` 起两种离线诊断
也接受 pcapng，`v2.48.0` 起文件还可为 gzip 压缩），`v2.15.0` 是 fleet 冷却
恢复探测；清单标注“已实现”的基础增量已随相应标签交付，未实现项仍须保持
“未实现”状态。这里没有第三方安全审计、真实伊朗/俄罗斯网络测量或浏览器抓包
拟合结论。项目继续按**实验性软件**处理；旧文件格式和旧线上会话不会自动迁移。

## 1. 当前增量：链接、整形与面板访问策略

| 项目 | 状态 | 可核验实现和边界 |
| --- | --- | --- |
| 程序/仓库名 `lc` | 已有 | 仓库、二进制 `lc`/`lcd`、面板、systemd 单元和归档名沿用小写 `lc`；旧文档中的 `LC-1` 是历史协议标签，不表示另一个产品。 |
| 线上常量统一 | 部分 | 协议规范名 `lc1`；既有握手 magic、HKDF 标签和帧注释含 `LC1`，是已部署的线标识，改成别的字节会破坏互操作。ALPN 为 `lc-quic-v1`，无品牌冲突；尚未做破坏性重命名。 |
| 链接格式 | 已实现（`v2.11.0`） | 导出使用 `lc://<base64url(JSON)>#<可选名称>`，`lc1://` 同义可导入；见 `internal/lc/sharelink.go`、`lc link`、`lc import-link`。 |
| 链接配置前缀 | 已实现 | 链接 payload 和导入后的节点名使用 `lc_*` 字段；其余旧 `server.json`/`client.json` 字段尚保留原 schema，未声称全量迁移完成。 |
| 一键导入 | 已实现（CLI） | 从链接生成私有 `client.json`、`client.key` 与可选 `ca.pem`，拒绝覆盖；面板/移动端单按钮和移动端 URI scheme 注册尚未实现。 |
| 离线多节点链接包 | 实验性（`v2.17.0`，仅 CLI / Go API） | `lc subscription export` 将 fleet 启用节点的私有 `lc://` 链接按序编为 `plain` 或标准 `base64`，排他写新建 `0600` 文件；`import` 从包在新目录生成 `node-NN` 配置及 `fleet.json`，默认 `priority`/30 秒冷却/关闭恢复探测，失败清理暂存。两者都含私钥，不是加密、在线订阅、自动刷新、远程撤销或 Clash/sing-box 兼容；旧 fleet 无需改动，也不自动迁移到面板或 GUI。详见 [SUBSCRIPTIONS.md](SUBSCRIPTIONS.md)。 |
| 显式受管订阅刷新 | 实验性（`v2.39.0`，仅 CLI / Go API） | `lc subscription follow -url HTTPS_URL -dir MANAGED_DIR [-interval 5m]` 串行拉取并整份协调自己创建/带有效标记的目录；原包 SHA-256 和 listen 相同零写，变化才私有暂存后两次重命名替换。失败继续保留最后成功目录；不保存 URL/token、不接管手工导入目录、不合并本地修改、不撤销旧身份、不热加载 fleet、不是常驻服务或单一原子交换；两次重命名间暂缺及残留恢复目录见 [SUBSCRIPTIONS.md](SUBSCRIPTIONS.md#实验性受管定时刷新v2390)。 |
| 强随机记录填充 | 已实现为启发式 | CSPRNG 每记录抽取 0..N 个认证零桶，`browser` 默认 N=12；密文看起来随机，桶内填充本身仍须为零以兼容旧读取端。并非抓包拟合的长度模型。 |
| 时序抖动 | 已实现为有界发送延迟 | 每个真实帧独立抽 `[0, lc_jitter_ms]`，`browser` 默认 4 ms；会降低大流量吞吐，不等于真实网站交互节奏；`legacy` 为 0。 |
| 空闲 CHAFF 默认增强 | 已实现（新模板） | 建议的两端均 `browser` 时 `idle_cover_ms=1800`，每次 1..3 条、载荷 16..2048 字节；旧配置仍 `legacy`，不自动发送 CHAFF。 |
| AnyTLS 风格开头填充 | 已实现思路，不兼容 AnyTLS | 首真实帧前 1..3 条随机长度认证 CHAFF；未实现 AnyTLS 协议，也不拟合其精确长度。 |
| 记录层整形面板编辑 | 已实现（`v2.49.0`） | “传输与指纹”的“流量整形”字段组提供 Legacy/Browser 档位选择及五个参数输入；Browser 零值预览为 12/1800/4/3/3，五项均须为非零整数并各自在 1..64、100..60000、1..500、1..16、1..8 内，单字段 0 明确报错；Legacy 禁用并归零三个仅 Browser 字段，填充与覆盖仍可显式设 0。保存走既有 `PUT /api/transport`，持久化 `server.json` 并随 bundle 下发，重启恢复，仅对新会话生效；不改变字段名、默认值、线格式，也不是新抗分析算法，详见 [TRANSPORTS.md](TRANSPORTS.md#31-当前-main浏览器启发式档与兼容)。 |
| 离线流量元数据报告 | 实验性诊断工具（`v2.16.0`；`v2.47.0` 起支持 pcapng 只读输入，`v2.48.0` 起文件可选 gzip 压缩） | `lc traffic-report -pcap FILE` 只读 classic pcap、pcapng 或单层 gzip 压缩的同类文件，汇总 IPv4/IPv6 TCP/UDP 单向流的原始线上字节、有效载荷、包长与到达间隔分布，支持 JSON；不做抓包、生成流量、解密或自动调参，不将观测等同于抗探测证明。两种格式的块/选项/时间戳解析、gzip 解压预算、分片、截断和资源上限口径见 [TRAFFIC_REPORT.md](TRAFFIC_REPORT.md)。 |
| 离线流量分布比较 | 实验性诊断工具（`v2.28.0`；`v2.47.0` 起支持 pcapng 只读输入，`v2.48.0` 起文件可选 gzip 压缩） | `lc traffic-compare -baseline FILE -candidate FILE` 只读两份 classic pcap、pcapng 或单层 gzip 压缩的同类文件（raw/gzip 可混用），按固定桶分别量化原始线上包长、有效载荷包长与单向流内非负间隙，报告三个总体变差距离和两侧样本数，支持 JSON；不配对逐包、不设通过阈值、不估计显著性、不生成流量、不自动调参。仅是无阈值的分布描述量，不是分类器或抗探测证明；口径与边界同在 [TRAFFIC_REPORT.md](TRAFFIC_REPORT.md)。 |
| 多节点本地入口 | 实验性基础实现（`v2.11.0`，CLI；`v2.15.0` 增加可选冷却恢复探测） | `lc fleet` 在一个 SOCKS5 端口后配置独立客户端；`priority` / `round-robin`，获取 LC 会话失败后冷却并尝试其他启用节点。可选 `recovery_probe_seconds` 默认关闭，开启后仅在 `Fleet.Serve` 活跃时重试冷却到期的启用节点；不迁移已有连接，不测网站/DNS/延迟，详见 [FLEET.md](FLEET.md)。 |
| 本地 SOCKS5 UDP 直连允许表 | 实验性可选（`v2.41.0`，独立客户端配置；fleet 边界见文档） | `lc_direct_udp_targets` 与 TCP 表独立、默认空，共用 64 条及每条至多 512 字节限制与规则语法。UDP 关联先应答本地入口，再由首个合法来源钉住关联并按每条数据报目标决定路径；每关联最多 64 个已建立直连目标，仅收已连接目标回包，失败丢包不回退。未命中惰性取得原中继流并可混用；中继流失效结束整份关联；命中不经 LC 会话、原生 QUIC 分片/填充/抖动、包信封、中继加密、配额、限速或统计，暴露本机出口与本地 DNS。fleet 在顶层认证/选路后才委派，不保证完全省去 fleet 会话；非可靠 UDP、TUN/全局分流、完整 LC-UDP 或抗探测证明，详见 [DIRECT_RULES.md](DIRECT_RULES.md#socks5-udp-配置与规则v2410)。 |
| 本地 TCP 直连允许表 | 实验性可选（`v2.40.0`，独立客户端配置；fleet 语义见文档） | `lc_direct_targets` 默认空，最多 64 条、每条至多 512 字节；只对显式精确 ASCII 域名、严格 `*.` 子域、字面 IP/CIDR 与端口匹配的 SOCKS5 CONNECT 直接拨号。匹配不解析 DNS、UDP 不变、失败不回退；独立客户端命中不建立 LC 会话，直连不计量/限额/审计，暴露本机出口和本地 DNS。fleet 已在选节点阶段获取/复用会话，故不因此绕过认证、选择或离线限制。非 TUN/全局规则，不提供直连加密或抗探测；详见 [DIRECT_RULES.md](DIRECT_RULES.md)。 |
| 节点认证存活探测、控制面采样与手工排序 | 实验性（`v2.18.0` 存活；`v2.32.0` 顺序 RTT 采样；`v2.33.0` 可选报告排序；`v2.38.0` 可选排序候选导出，仅 CLI / Go API） | `lc probe -config fleet.json` 按序对启用节点完成真实 LC-1 会话，并在中继认证准入后以新 `PING` / `PONG` 控制帧回显 16 字节随机 nonce；报告总握手延迟或归一化的超时/中断/错误。`v2.32.0` 的 `-samples N` 默认 `1`、允许 `1..10`，同一临时会话逐轮新随机 nonce，多轮另报 `rtt_ms` 与最小、中位、最大整数毫秒数；任一采样失败则节点失败，不输出部分样本，默认单轮形状不变。`v2.33.0` 的 `-rank` 默认关闭；启用后单轮按 `latency_ms`、多轮按 `rtt_median_ms` 升序排列成功项，失败置后，同分稳定保留配置顺序，仅追加顶层 `ranked_by`。`v2.38.0` 的 `-save-ranked NEW_FILE` 还须不带 `-node`：全部成功才另写排序后的新候选，启用在前、禁用原序在后，默认不物化、跨目录相对路径改绝对、已有目标拒绝、不改源或运行实例，不自动切换或热加载，非事务且可能含明文凭据。不重复握手、不打开目标流、不测网站、吞吐或丢包、不自动优选、不写回配置、不改变运行中 fleet 的冷却/路由。要求新版中继支持第 10/11 型帧，旧中继会拒绝；详见 [PROBE.md](PROBE.md)。 |
| 面板到期与并发会话上限 | 已实现（`v2.11.0`，`01cd363` 托管验证并随标签发布） | “客户端 → 访问设置”与 `PATCH /api/clients/{id}` 可保存可选到期时间及每客户端已认证 LC-1 会话上限（`max_devices` 为接口字段名，不是物理设备数）；到期或降低上限会主动撤销已准入会话，详见 [DASHBOARD.md](DASHBOARD.md#到期与并发会话上限)。仅 `lcd` 面板管理的接入执行，客户端 bundle/线协议不变；不等于限速、流量配额或设备指纹。 |
| 分传输与分客户端流量总账 | 已实现（`v2.11.0`，`6b8cf0c` 托管验证，随标签发布） | 按有效载荷、认证记录和协议开销分列，概览显示进程累计总账，传输卡片按载体、客户端列表按身份显示各自计数；真实安装的默认与 rootless 两档均由 Chromium 验证 gRPC 回环 32 KiB。它是进程内内存统计，重启归零；开销不是算力计费，不含外层传输封装，详见 [DASHBOARD.md](DASHBOARD.md#流量与在线统计)。 |
| 持久化有效载荷配额 | 已实现为软预算（`v2.12.0`） | 每客户端可选 `traffic_quota_bytes`，只累计已准入会话成功转发的上下行 SOCKS 有效载荷；耗尽撤销旧会话并拒绝新会话，在线或排空时不能离线重置。检查点落盘、崩溃可能遗漏尾数、并发在途块可软超限，不是硬封顶、账单或带宽限制，详见 [DASHBOARD.md](DASHBOARD.md#有效载荷配额v2120)。 |
| 每身份有效载荷聚合限速 | 实验性可选（`v2.14.0`，`0205ab6` 托管验证） | 可选 `traffic_rate_bytes_per_sec`，默认不限；令牌桶对已准入会话的 SOCKS TCP/UDP 有效载荷上下行共享整形，支持流切片等待、整数据报信用、撤销取消和热更新。是本地发送背压和软整形，保留突发、调度延迟和超大 UDP 单包超额，不改变线协议/bundle，不是物理链路硬限速、按内容分类或账单，详见 [DASHBOARD.md](DASHBOARD.md#有效载荷聚合限速实验性) 与 [v2.14.0 发布说明](RELEASE_v2.14.0.md)。 |
| 可选远程 HTTPS 管理面板 | 实验性基础入口（`v2.19.0`）；可选客户端 mTLS（`v2.20.0`） | `-panel-tls-listen` / `LC_PANEL_TLS_LISTEN` 默认关闭；显式设置后同进程新增 TLS 1.3 HTTPS listener，复用同一管理应用与 API。证书默认复用中继，亦可由 `LC_PANEL_TLS_CERT` / `LC_PANEL_TLS_KEY` 成对指定独立 PEM；TLS 响应 HSTS，HTTPS 会话 Cookie `Secure`。`v2.20.0` 可另设 `-panel-tls-client-ca` / `LC_PANEL_TLS_CLIENT_CA`，仅该 HTTPS listener 要求可信客户端证书；明文回环入口仍运行、LC-1 中继与客户端 bundle 不变。无自动签发/续期/轮换、CRL/OCSP、热重载、跳转、管理员身份映射/RBAC 或防火墙自动化；配置与边界见 [PANEL_HTTPS.md](PANEL_HTTPS.md) 与 [PANEL_MTLS.md](PANEL_MTLS.md)。 |
| 命名运维账户与面板 RBAC | 已实现（`v2.24.0`） | 内置主管理员保留，新增持久化命名 `admin`/`viewer`、独立 Argon2id 凭据与服务端会话角色绑定；viewer 只读且概览脱敏，账户变更撤销该账户全部会话。不是 OIDC/通用强制 MFA、细粒度授权或 mTLS 身份映射，不改客户端或 LC-1 线协议；详见 [RBAC.md](RBAC.md)。 |
| 命名运维账户可选 TOTP | 实验性可选（`v2.52.0`；`v2.53.0` 增加一次性恢复码，默认关闭） | 命名 `admin`/`viewer` 可经 `POST /api/operators/{id}/totp` 生成待确认的 20 字节随机 Base32 密钥并一次性取得 `otpauth://` URI（RFC 6238，HMAC-SHA1、6 位、30 秒、±1 步），`…/totp/confirm` 校验动态码后启用、生成 10 枚一次性恢复码并撤销该账户全部会话（确认不消耗该码）；确认与 `POST …/totp/recovery-codes` 的响应含仅返回一次的明文 `recovery_codes`，后者立即作废旧未使用码但不撤销会话，未启用返回 `409`；`DELETE …/totp` 关闭、清密钥/已用步/恢复码盐与摘要并撤销会话，未启用返回 `409`。恢复码为 10 位 Crockford 风格 Base32（显示 `XXXXX-XXXXX`），仅保存 16 字节随机盐的 HMAC-SHA256 摘要；`panel.json` 新增可省略的 `totp_recovery_salt`/`totp_recovery_hashes`，列表仅返回剩余数 `totp_recovery_remaining`。启用后登录先验口令再验可选 `totp` 或 `recovery_code`（后者非空时优先，不区分大小写并接受无连字符/空白分隔）；缺失/错码/重放为带 `code` 的 `401`，恢复码无效/重用为 `code: invalid_recovery_code`；动态码成功先原子持久化最高已接受时间步、恢复码成功先原子移除该枚摘要，均在建会话前，重启后仍防重放，落盘失败 `500` 不建会话。缺失/错码/重放及错误/重用恢复码计入 v2.51 可选节流；四个管理动作记元数据审计，绝不含密钥/URI/动态码/明文恢复码/盐/摘要。TOTP 密钥明文随 `panel.json` 保存，旧版 lcd 会按仅口令接受并在保存时丢弃字段；内置主管理员始终纯口令。不是强制 MFA、WebAuthn、短信/邮件验证码、OIDC 或防钓鱼，管理员可代登记/重新生成/关闭，没有无需管理员的自助找回，不能防御主管理员口令泄露、会话被盗、主机被控或离线读盘，不保护 LC-1 客户端；详见 [DASHBOARD.md](DASHBOARD.md#命名运维账户可选totpv2520实验性) 与 [RBAC.md](RBAC.md)。 |
| 面板管理操作审计 | 实验性（`v2.26.0`；`v2.27.0` 增加只读管理员视图） | 成功的客户端、传输、通知与命名账户操作以固定动作名持久化元数据，与业务分别原子保存；容量 256、序号单调、重载保留、无清空接口。仅管理员可读且 viewer 拒绝；不记请求体/秘密/登录事件，非不可变、事务或集中日志。审计写失败可返回 500 而业务已生效。`v2.27.0` 仅在仪表盘展示已有事件、累计/保留/容量，支持手动及可见时每 15 秒刷新，不新增后端范围或日志操作；详见 [DASHBOARD.md](DASHBOARD.md#管理操作审计v2260实验性) 与 [只读审计视图](DASHBOARD.md#只读审计视图v2270实验性)。 |
| 管理员登录结果审计 | 实验性（`v2.50.0`） | 内置主管理员与命名 `admin`/`viewer` 的 `POST /api/auth/login` 成功/失败元数据存入独立的有界环，容量 128、序号单调、随 `panel.json` 持久化；`GET /api/auth-audit` 仅管理员可读，`viewer` 返回 403。UI 在“操作审计”页新增只读的“管理员登录结果”区块，沿用刷新/可见时轮询，无写/清空/导出接口。成功登录的审计写失败会撤销会话并返回 500，失败路径附记尽力而为不改变原 401；失败记录可被匿名请求填满、不防篡改，不限速/锁定/告警。详见 [DASHBOARD.md](DASHBOARD.md#管理员登录结果审计v2500实验性)。 |
| 面板管理员登录失败节流 | 实验性可选（`v2.51.0`，默认关闭） | `-login-throttle-failures` / `LC_LOGIN_THROTTLE_FAILURES`（`0` 关闭、`1..100`）与 `-login-throttle-seconds` / `LC_LOGIN_THROTTLE_SECONDS`（默认 `300`，开启时 `1..86400`）显式开启后，按尝试账户名统计连续失败：达到阈值的那次在完成本次校验与约 180 ms 延迟后返回 `429` 与整数 `Retry-After`，随后固定锁定窗口内的请求直接返回同样的 `429`，不跑口令哈希、不等待、不建会话，正确口令亦拒；阈值内仍约 180 ms 后 `401`，完整成功后清除，会话或落盘失败返回 `500` 不重置。内存表最多 1024 键、空闲过期、满时先清过期再淘汰最旧、重启清空；内置主管理员/命名/未知合法名/非法名桶相互隔离，不按 IP、不持久化、不告警，不防分布式猜测或已知账户名的临时锁定 DoS。`429` 尽力记入登录结果环，登录页显示独立中英文文案；默认关闭行为不变，不是通用限速、MFA 或账户锁定管理。详见 [DASHBOARD.md](DASHBOARD.md#管理员登录失败节流v2510实验性)。 |
| 外发 Webhook 可选请求签名 | 实验性（`v2.31.0`） | 在默认关闭的生命周期通知上另设默认关闭的 HMAC-SHA256 签名；32–256 字节只写密钥随 `panel.json` 持久化，`X-LC-Timestamp` 与 `v1=` 摘要覆盖原始 JSON 请求体及时间戳；重试同体，密钥轮换/清除会丢弃尚未开始的旧任务，在飞请求可自然完成。不提供自动防重放、密钥发现/托管、独立加密、送达确认或事务一致性；详见 [DASHBOARD.md](DASHBOARD.md#生命周期-webhookv280v2310-可选-hmac-sha256-签名)。 |
| lc 自有 QUIC 包信封（legacy AEAD） | 实验性可选（`v2.13.0`） | 仅 `quic` 模式的 UDP 外层；默认 `none`，可选历史名 `salamander` 的 lc 自有 ChaCha20-Poly1305 数据报封装、29–32 字节开销，16–128 字节预共享密码随受保护配置与 bundle 下发。这个保留档不是原生 Salamander 或 Hysteria 互操作，无独立防重放、GSO/ECN/PMTU 或抗分类实证，详见 [TRANSPORTS.md](TRANSPORTS.md#实验性可选的-quic-包信封v2130)。 |
| 原生 Salamander 同格式包层 | 实验性可选（`v2.29.0`） | 仅 `quic` 模式的外层数据报；`salamander-native` 使用随机 8 字节盐 + `BLAKE2b-256(PSK \|\| salt)` 循环 XOR 掩码，4–1024 字节 PSK，开销固定 8 字节，无标签/填充/独立认证。数据报构造对照 apernet/hysteria 上游源码并用独立金标准向量核验；未做原生对端端到端互通。不是完整 Hysteria2 协议、独立安全层或抗分类实证；详见 [TRANSPORTS.md](TRANSPORTS.md#实验性可选的-quic-包信封v2130)。 |
| 原生 QUIC 数据报应用层分片 | 实验性可选（`v2.30.0`；`v2.35.0` 可选发送冗余；`v2.36.0` 可选固定长度填充；`v2.37.0` 可选发送前延迟；`v2.45.0` 可选单擦除异或校验；`v2.46.0` 接入面板与 bundle） | `lc_quic_datagram_fragment_size: 0` 默认关闭；两端启用 `lc_quic_datagrams` 后可设 `128..1200`，将大 `LC1D` 拆成 16 字节头的不可靠 `LC1F` 分片，并在原生通道上按会话有界乱序重组。`v2.35.0` 可另设 `lc_quic_datagram_fragment_redundancy: 0..2` 控制每片额外副本，接收端以五秒/256 个消息号完成窗口抑制乱序重复，非永久恰好一次。`v2.36.0` 的 `lc_quic_datagram_padding: true` 须同时启用原生数据报与 `134..1200` 字节分片上限，以六字节 `LC1P` 包裹每个出站 `LC1D`/`LC1F` 并零填充到该上限；未分片阈值为 `F-6`，冗余副本也逐份填充；启用端接受 `LC1P` 与普通帧，禁用端丢弃 `LC1P`。`v2.37.0` 的 `lc_quic_datagram_jitter_ms: 0..500` 默认 `0`，非零须启用原生数据报但不依赖分片、冗余或填充；每条出站原生消息用系统 CSPRNG 抽取一次 `[0, 上限]` 纳秒级延迟，在首片/首副本前等待，所有分片与副本共享，后续消息独立；仅发送端本地，不改线格式、不要求接收端同值，可能增加延迟，不调度外层 QUIC 或可靠流。`v2.45.0` 的 `lc_quic_datagram_fec: true` 默认关闭，须同时启用原生数据报与非零分片，两端各自开启；发送端在全部数据片及冗余副本后只发一帧 16 字节头 `LC1E`，接收端在原有五秒/32项和完成窗口内以异或补一个缺口并继续原验证，不改 padding/jitter/redundancy 或加密语义，新增校验帧计入发送量，不保证恢复或性能。`v2.46.0` 仅将该字段接入 Web 控制台复选框与客户端 bundle，默认仍未勾选、不要求填充下限，面板重存不再清零。仅上述自有实验增量，不加密、不隐藏外层流量或时序，无重传/确认、非拥塞算法、非 Gecko 线兼容；仅 lc 内置 SOCKS5 UDP 原生路径，客户端与服务端均需按需更新并配置，详见 [TRANSPORTS.md](TRANSPORTS.md#实验性原生-quic-数据报分片v2300)。 |
| XHTTP 上下行分离 | 未实现 | 当前每种载体仍是对称双向流。 |
| 外层与内层混合 KEX；后量子签名 | 两层混合 KEX 与内层 ML-DSA-65 身份均为实验性可选（外层 KEX `v2.42.0`，内层 KEX `v2.43.0`，内层 ML-DSA-65 `v2.44.0`）；后量子证书认证未实现 | 外层 `transport.lc_tls_hybrid_pq: true` 仅在 `golang` 指纹下可用，强制标准 Go TLS 1.3 新握手只允许 `X25519MLKEM768` 并禁会话票据，覆盖五种载体（QUIC 仍用自身 ALPN）；不自动回退，Go 默认可能使旧端意外互通。内层 `lc_inner_hybrid_pq: true` 须两端显式启用，对任意载体/指纹用固定长度 `LCQH` 握手把临时 X25519 与 ML-KEM-768 的共同共享秘密作为 IKM，保留 Ed25519 身份认证与 AES-256-GCM 记录；错配拒绝、无降级、不主动断旧会话。`v2.44.0` 可在该内层开关上手工另配独立 ML-DSA-65 密钥与对端 pin，新会话改走 `LCMH` v3/`LCMF`，同时验证 Ed25519 与 ML-DSA-65；`lc mldsa-keygen` 只造种子，不自动写配置、不管理证书，也不经面板或 bundle 下发。两个 KEX 开关互相独立；ML-DSA 依赖内层混合开关且不替代经典 Ed25519，详见 [TRANSPORTS.md](TRANSPORTS.md#22-lc-1-内层混合后量子握手v2430实验性)、[独立 ML-DSA-65 身份档](TRANSPORTS.md#23-独立-ml-dsa-65-内层身份v2440实验性) 与 [PROTOCOL.md](PROTOCOL.md#34-可选独立-ml-dsa-65-身份认证v2440实验性)。 |
| LC-REALITY 证书借用、透明回落、spiderX | 未实现 | 当前是普通真实证书 TLS + 可选 cover upstream；不能把名称或本增量当作 REALITY 已交付。 |

### 兼容矩阵

- 旧 `v2.10.0` 配置没有 `lc_traffic_profile`，归一化后规范值仍为空（语义为
  `legacy`），原明文/密文已配置字段意义不变；新版本不会偷偷向旧对端发新模板
  CHAFF。显式写 `legacy` 也规范化为原空值，方便保持旧配置和面板结构兼容。
- 新 `lc init` 两端为 `browser`，需两端都支持第 9 型帧。当前无能力协商，
  不能把一个 `browser` 端与只支持 legacy 的对端视为受支持的完整档位。
- `browser` 是协调发送策略，没有新握手、版本号或 magic；`legacy`/`browser`
  在记录层可互读对方发来的合法帧（前提是对端能识别 CHAFF），但掩护强度会
  不对称。完整保护要求两端同步配置并重启；序列化中的改动只影响新进程读取
  的配置，不会热迁移已有会话。
- 自更新只替换二进制，不合并/重写现有配置。升级后旧配置仍走 `legacy`；
  想采用新档位需主动改两端配置并成对重启。链接导出会规范化其 payload 中的
  传输为 `browser` 默认，这是显式导出动作，不是升级副作用。

### 链接安全

`lc://` 是自包含能力凭证，不是匿名邀请码：base64url 不是加密，任何拿到链接的
人都能取得客户端 Ed25519 私钥并冒用到服务器轮换/停用该设备为止。链接可能还
包含私有 CA PEM。不要提交、写日志或经不可信信道发送；泄露后应由管理员轮换
该客户端身份。当前没有链接加密口令、过期时间或服务器动态签发。导入只做格式、
范围和公私钥一致性检查，不联网验证节点真的可达。

## 2. 后续优先级（尚未实现，不得由本文件标题推断为已有）

1. **优先级 1 剩余**：设计并独立审计 LC-REALITY 或明确实验性兼容子集
   （shortId、X25519 认证、target、spiderX、证书借用、未认证透明回落），
   以及抓包驱动的流量参数评估；`v2.16.0` 只交付后者的离线统计工具基础，
   `v2.28.0` 增加固定分桶的离线分布比较，仍没有真实浏览器/网络捕获拟合、
   阈值或对照验证。保留 legacy 作为默认
   兼容档直到完成。
2. **优先级 2**：`v2.25.0` 增加默认关闭、仅供内置 lc SOCKS5 UDP 使用的 RFC 9221
  原生 QUIC 数据报关联；`v2.30.0` 在此路径上增加可选的 `LC1F` 分片/重组，
  `v2.35.0` 增加默认关闭的逐片冗余副本与近期重复抑制，`v2.36.0` 增加默认
  关闭的确定性固定长度 `LC1P` 填充（不隐藏外层 QUIC 包长、时序或包数），
  `v2.37.0` 增加默认关闭的发送端本地随机发送前延迟（不调度外层包、
  不保证降低可区分性），
  `v2.45.0` 增加默认关闭的单擦除异或校验，仅在一帧覆盖该消息、其它所需
  数据片仍在有界窗口内时补一个缺口，不提供通用纠删码、确认或重传，
  `v2.46.0` 仅把它接入面板与 bundle、不改变线格式或恢复边界，仍是无确认/重传的
  不可靠试验且不保证性能；`v2.29.0` 在可选的 QUIC 包信封内增加上游 Salamander
  同格式的盐值 XOR 掩码，已有独立向量和环回测试，但尚未运行原生对端的端到端
  互通实验。`v2.13.0` 的 legacy `salamander` 仍是 lc 自有 AEAD，不能把两档
  混称。完整 Hysteria2 协议互操作、LC-UDP 套接字套件、Brutal 带宽/丢包补偿、
  Gecko 分片、经测量的抗探测有效性等仍待实现；也不能把 QUIC 可靠流中的 SOCKS
  UDP 叫原生 UDP 加速。
3. **优先级 3**：Android/Windows 官方 GUI/TUN、分流规则与 geoip/process、
   Clash/sing-box 等第三方订阅互操作与在线订阅服务、节点测速。`v2.17.0`
   只交付 lc 自有链接的离线 plain/标准 base64 文件包及导入到新 fleet 目录，
   不表示第三方订阅或在线拉取已实现。仅 CLI 的 `lc fleet` 新连接冷却
   分流是实验性基础增量；`v2.15.0` 增加默认关闭的 LC 会话主动恢复探测，仍无
   会话热迁移、外部吞吐测速或完整自动故障转移；`v2.18.0` 的 `lc probe` 是
   按需认证存活确认，`v2.32.0` 只增加同会话的控制面顺序 RTT 诊断，
   `v2.33.0` 仅可按当次报告的延迟字段手工参考排序；`v2.38.0` 可把成功
   顺序另存为候选供人工审阅及手动启动，仍不改运行配置、不自动重载，也不是
   带宽/吞吐测速、自动优选、长期质量评分或自动故障转移。`v2.40.0` 与
   `v2.41.0` 仅在独立客户端内置 SOCKS5 TCP CONNECT、UDP ASSOCIATE 上分别
   增加显式目标允许表，不是 TUN、系统分流、域名嗅探、进程/GeoIP、可靠
   UDP、完整 LC-UDP 或加密直连。fleet 的 TCP 允许表仍须先经选路/会话阶段，
   UDP 允许表也不能绕过 top-level 认证或离线节点限制；命中只省对应中继流。
   `v2.39.0` 的
   `subscription follow` 只是客户端显式前台拉取自己管理的私有格式目录，
   仍不提供后台订阅服务、第三方格式互操作、到期撤销或运行中热更新。
4. **优先级 4**：到期时间与并发会话上限、进程内分传输/分客户端流量总账，
   以及 `v2.12.0` 的持久化配额软预算已有基础实现；后者不是带宽控制或精确
   账单。每身份有效载荷令牌桶是 `v2.14.0` 默认关闭的实验软整形，不是线速
   探测或带宽补偿。`v2.19.0` 新增的直接 HTTPS 管理入口是基础实现，不等于
   完整远程访问网关；`v2.20.0` 的 mTLS 只在显式配置的 HTTPS listener 上
   增加客户端证书验证，不等同于身份映射、RBAC、自动撤销或证书生命周期。
   在线/第三方订阅、多路径调度与端口跳跃仍未实现；`v2.24.0` 的命名管理账户
   与两档面板 RBAC 已交付，但不等于 OIDC/外部目录、细粒度多租户授权、通用
   强制 MFA、防篡改/不可变审计或持久化会话；`v2.52.0` 仅为命名账户增加默认
   关闭的可选 TOTP 第二因子（密钥明文随 `panel.json` 保存，内置主管理员仍为
   纯口令），`v2.53.0` 为其增加仅保存加盐键控摘要的一次性恢复码；它们不是
   强制多因子、防钓鱼认证或对主管理员口令/主机的保护；
   `v2.26.0` 仅有界记录成功变更元数据，
   `v2.27.0` 只为这些已有记录增加管理员只读视图；`v2.50.0` 另以独立 128 条
   环保存管理员登录成功/失败结果并提供只读仪表盘呈现，但不提供完整登录
   历史、限速告警、防篡改、事务一致性或远程集中取证。不能把
   会话上限、字节配额、软整形或基础 TLS/mTLS 入口宣传为精确账单、硬限速、
   生产级控制面或 Brutal 带宽补偿。
5. **优先级 5**：后量子完整路径、ECH、CDN 友好模式、XHTTP 风格分离；
   独立威胁模型、抗探测测量工具、第三方审计。`v2.42.0` 仅为标准 Go TLS
   外层新握手交付默认关闭的混合 KEX 限制，`v2.43.0` 另为内层新握手提供
   独立的 X25519+ML-KEM-768 实验开关，`v2.44.0` 为该内层新握手增加可选的
   独立 ML-DSA-65 身份签名，且仍要求原 Ed25519；证书与 TLS 身份认证仍是
   经典算法，后量子 CA/证书验证、ECH、完整后量子路径与独立审计仍未完成。

## 3. 验证原则

所有 Go 编译和测试只在 GitHub Actions 的 Linux runner 上执行；本地仅静态
格式化/差异检查。新增单测覆盖档位归一化/拒绝越界、随机桶和旧读取端兼容、
认证开头填充/延迟上界/空闲突发，以及链接往返、篡改拒绝、不安全覆盖和导入
后真实 `NewClient` 身份加载。`v2.45.0` 另以 Linux 单测检查 `LC1E` 编码、
带零尾载荷的任一单缺恢复、迟到/重复校验与多缺后补回一片、非法帧和窗口
淘汰，以及发送端只在全部分片后发送一帧且不省略/增加计量；多载体集成中的
原生数据报场景同时检查手工 `lc_quic_datagram_fec` 的端到端恢复，不把它
当作物理抗丢包或抗探测证明。`v2.46.0` 不改变 Go 线协议，新增面板 API 测试
核对 `lc_quic_datagram_fec` 的合法保存回显、非法依赖与类型拒绝且在线配置
不变、bundle 与重启及 `server.json` 持久化，以及仅校验时 128 字节分片
下限合法；真实 Chromium 验收覆盖复选框初始禁用、随非零分片启用、133 时
只清除填充、阈值清零与切换载体清除、恢复阈值不暗中恢复，以及保存后刷新
保留。多载体集成测试要求同一 payload 经 HTTPS/gRPC/
WS/httpupgrade/QUIC 的 `browser` 档端到端回显。`v2.47.0` 不改变 Go 线协议、
配置或面板，新增 Linux 单测覆盖 pcapng 的 SHB/IDB/EPB/旧 Packet Block、
section 字节序切换、多接口与跨 section 不同 link type 的逐包解析、
`if_tsresol` 十进制/二进制分辨率与
`if_tsoffset`、未知块跳过、Simple Packet Block 拒绝、各类格式/限额错误，
并核对混合流 pcapng 与 classic 报告完全一致、classic 与 pcapng 比较的三项
样本数一致且距离为零。`v2.48.0` 同样不改 Go 线协议、配置或面板，新增 Linux
单测覆盖 gzip 包装的 classic pcap 与 pcapng 报告一致性、头元数据忽略、多
member、raw/gzip 与 classic/pcapng 比较混用、无效/损坏/截断/尾随垃圾、解压
字节恰好等于上限与超一字节的拒绝，以及 `CompareTrafficFiles` 的错误归属。
`v2.49.0` 同样不改 Go 线协议，新增面板 API 单测核对 Browser 零值默认归一化、
显式五参数保存回显、十种非法 Browser 值或 Legacy 新字段依赖的拒绝且失败后
在线配置不变、Legacy 显式归零与重启后 `server.json`/概览/bundle 一致；真实
Chromium 验收扩展既有测试，覆盖档位选择、仅 Browser 字段的禁用与归零、零值
预览默认、单字段零值与越界的报错提示、保存成功通知、刷新后持久化以及切回
Legacy 恢复。首轮非标签运行因新档位下拉框复用 `.transport-select` 与旧
strict locator 冲突而在两档浏览器失败，改为独立样式类后重跑通过；失败运行
未计为通过证据。正式附注标签 `v2.49.0` 的
[Test #53004606978](https://github.com/LegspCpd/lc/actions/runs/53004606978)、
[Build #53004606931](https://github.com/LegspCpd/lc/actions/runs/53004606931)
与
[Acceptance and Release #53004801456](https://github.com/LegspCpd/lc/actions/runs/53004801456)
全部成功，其中两档真实 Chromium 各 `4 passed`；公开 Release 的 36 个资产
（273532485 字节）已全部下载复算，摘要零不匹配。完整提交、时间与定位值见
[v2.49.0 发布说明](RELEASE_v2.49.0.md)。

`v2.50.0` 不改 Go 线协议、配置格式默认值或权限矩阵，新增 Linux 单测核对登录
结果环的容量与单调高水位、倒序读取、UTC、`panel.json` 重开持久化、快照隔离、
写失败时内存回滚，以及不可信尝试名的长度/控制字符归一回退；真实 HTTP 单测
覆盖内置与命名账户的成功/失败记录、字段最小化、无口令泄漏、匿名 401、
命名 viewer 403、命名 admin 与主管理员可读、登出/初始化/变更日志不入该环，
并验证成功登录无法落盘时返回 500、不写 Cookie 且撤销刚创建的会话。真实
Chromium 验收扩展现有默认与 rootless 两档流程，核对新只读区块、累计/保留/
容量、最新在前、成功与失败行、操作者短 ID 与角色、无口令泄漏以及无新增写
控件；它是仓库内合成流程，不是独立渗透、真实攻击检测或合规审计结论。
实际托管运行结果、正式标签与公开资产证据见
[v2.50.0 发布说明](RELEASE_v2.50.0.md)。
`v2.50.1` 不改这些认证或面板路径，新增自更新解压归档的成员上限边界单测，
并由打包脚本在每次候选和标签验收中限制新归档条目数；它修复的是旧安装能否
读取新发布归档，不是放宽摘要校验、二进制大小或解包总量限制。修复提交
`d4b8420747f250ecd7d3961938342fc0ea51d61c` 的候选
[Test 53017126190](https://github.com/LegspCpd/lc/actions/runs/53017126190) 3/3、
[Build 53017126229](https://github.com/LegspCpd/lc/actions/runs/53017126229) 18/18
与非标签
[Acceptance 53017315745](https://github.com/LegspCpd/lc/actions/runs/53017315745)
三个适用作业成功；正式附注标签 `v2.50.1` 指向该提交，其
[Test 53017961399](https://github.com/LegspCpd/lc/actions/runs/53017961399) 3/3、
[Build 53017961397](https://github.com/LegspCpd/lc/actions/runs/53017961397) 18/18
与
[Acceptance and Release 53018150275](https://github.com/LegspCpd/lc/actions/runs/53018150275)
6/6 全部成功，两档真实 Chromium 各 `4 passed`（默认 `43.9s`、rootless
`45.4s`），公开下载默认安装的自更新步骤通过。公开 Release 的 36 个资产已
全部下载复算，摘要零不匹配；17 个归档为 23–24 个成员，低于 `v2.50.0`
旧读取端的 64 项上限。完整提交、时间与定位值见
[v2.50.1 发布说明](RELEASE_v2.50.1.md)。

`v2.53.0` 不改 Go 线协议、配置格式默认值、权限矩阵或启动参数，为命名账户可选
TOTP 增加一次性恢复码。新增 Linux 单测覆盖恢复码字母表/长度/去重、大小写与
无连字符/空白规范化、盐与 HMAC-SHA256 摘要、确认响应 10 枚一次性明文及列表
仅剩余数、无横线小写登录成功且仅消耗一枚、错码/重用/畸形码拒绝且无会话、
重新生成后旧码失效而新码可用且保留当前会话、停用清除盐与摘要、重启后重放
拒绝、坏盘时登录/重新生成/停用回滚且不建会话、viewer 403、四个审计动作顺序与
审计/登录结果/账户列表不含密钥或明文恢复码。真实 Chromium 验收扩展现有默认与
rootless 两档流程，覆盖锁定的一次性恢复码视图、勾选保存后才能完成、恢复码
模式切换、空码/错码/重用提示、重新生成、剩余数显示与停用后的纯口令登录。
实际托管运行结果、正式标签与公开资产证据见
[v2.53.0 发布说明](RELEASE_v2.53.0.md)。

## 4. 实际验收记录（按时间倒序）

- `v2.27.0` 是管理面只读审计视图：服务端审计契约不变，仪表盘读
  `GET /api/audit`，管理员可查看总账、保留数、容量与最新在前的事件；viewer
  无入口且直连拒绝。功能提交 `5e946c5` 的旧断言误把创建类审计原状态
  `201` 固定期待为 `200`，两档浏览器均在测试断言处失败；修正提交
  `309ecab` 只放宽这条 E2E 断言，未改生产代码。修正末提交的 `main`
  [Test 52747537271](https://github.com/LegspCpd/lc/actions/runs/52747537271)
  3/3、[Build 52747537297](https://github.com/LegspCpd/lc/actions/runs/52747537297)
  18/18；非标签
  [Acceptance and Release 52747757147](https://github.com/LegspCpd/lc/actions/runs/52747757147)
  的暂存核对、默认与 rootless 真实 Chromium 验收全部通过，两档各
  `4 passed`（`35.8s`、`35.7s`），该非标签运行按预期跳过发布与下载冒烟。
  正式 annotated tag 对象 `3cae083` 指向 `af96945`；标签
  [Test 52748948552](https://github.com/LegspCpd/lc/actions/runs/52748948552)
  3/3、[Build 52748948657](https://github.com/LegspCpd/lc/actions/runs/52748948657)
  18/18、[Acceptance and Release 52749274937](https://github.com/LegspCpd/lc/actions/runs/52749274937)
  6/6 成功，正式两档各 `4 passed`（默认 `42.4s`、rootless `41.6s`），并完成
  公开下载安装冒烟。公开 36 个资产、合计 264,980,790 字节及实测摘要见
  [v2.27.0 发布说明](RELEASE_v2.27.0.md)。此增量是前端呈现与浏览器验收，
  不改服务端审计模型，也不扩大其不可变、告警或合规边界。
- `v2.26.0` 是可选的实验性有界管理操作元数据审计，不改客户端、线协议、传输、
  Web 界面或默认配置。修正后的功能末提交 `74c6361` 的 `main`
  [Test 52741516689](https://github.com/LegspCpd/lc/actions/runs/52741516689)
  3/3、[Build 52741516620](https://github.com/LegspCpd/lc/actions/runs/52741516620)
  18/18；正式 annotated tag 指向 `ebca181`，标签
  [Test 52742118940](https://github.com/LegspCpd/lc/actions/runs/52742118940)
  3/3、[Build 52742118927](https://github.com/LegspCpd/lc/actions/runs/52742118927)
  18/18、[Acceptance and Release 52742426909](https://github.com/LegspCpd/lc/actions/runs/52742426909)
  6/6 成功（两档既有真实 Chromium 验收、公开资产发布及公开下载安装冒烟）。
  新增后端范围由 Linux Go 单元/竞态测试覆盖；不是浏览器端审计界面、防篡改、
  事务回滚或登录审计的验证。公开 36 个资产及摘要证据见
  [v2.26.0 发布说明](RELEASE_v2.26.0.md)。
- `v2.20.0` 为默认关闭的实验性 HTTPS 客户端证书 mTLS 门禁。功能提交
  `7db66c1f3542ef255dfb12becb3dbf6d79f9a2ba` 经
  [Test 52679798453](https://github.com/LegspCpd/lc/actions/runs/52679798453)
  3/3、[Build 52679798389](https://github.com/LegspCpd/lc/actions/runs/52679798389)
  18/18 和
  [Acceptance 52679956586](https://github.com/LegspCpd/lc/actions/runs/52679956586)
  的暂存产物、两档真实 Chromium 验证；两档各 `3 passed`（默认 `30.5s`、
  rootless `31.5s`）。说明提交
  `ce1fb31522eb92e05876b01ebefa8fd562c7c935` 在 `main` 又通过
  [Test 52680935908](https://github.com/LegspCpd/lc/actions/runs/52680935908)、
  [Build 52680935936](https://github.com/LegspCpd/lc/actions/runs/52680935936)
  与 [Acceptance 52681099549](https://github.com/LegspCpd/lc/actions/runs/52681099549)。
  正式标签 `v2.20.0` 的
  [Test 52681711435](https://github.com/LegspCpd/lc/actions/runs/52681711435)
  3/3、[Build 52681711444](https://github.com/LegspCpd/lc/actions/runs/52681711444)
  18/18、[Acceptance and Release 52681870104](https://github.com/LegspCpd/lc/actions/runs/52681870104)
  6/6 全部成功。标签浏览器默认档 `3 passed (30.0s)`、rootless 档
  `3 passed (26.4s)`，均包含 OpenSSL 临时 PKI 下的持证成功/无证拒绝及真实
  Chromium 出示客户端证书后的首次设置与刷新；默认端口仍明文可达，中继 TLS
  配置不受影响。mTLS 增量本身不提供自动登录、管理员身份映射/RBAC、CRL/OCSP、
  热重载或公网 CA 的验证。发布的 36 个公开资产、两档公开下载安装冒烟与摘要校验见
  [v2.20.0 发布说明](RELEASE_v2.20.0.md)。
- `v2.19.1` 是取消错误分类的维护补丁。归档证据提交 `87b47ba` 的 `main`
  流水线在既有探针测试中发现 `ws-utls` 过期 socket 返回普通 timeout 而非
  context 截止错误；`9b7675a` 的窄化归一与三个确定性单测经
  [Test 52675807405](https://github.com/LegspCpd/lc/actions/runs/52675807405)
  3/3、[Build 52675807353](https://github.com/LegspCpd/lc/actions/runs/52675807353)
  18/18 和 [Acceptance 52675971543](https://github.com/LegspCpd/lc/actions/runs/52675971543)
  的两档真实 Chromium、产物核验均通过。没有改线协议或放宽断言，仍为实验性
  回环/托管验证。补丁说明提交 `1a93f31` 在 `main` 的
  [Test 52676614342](https://github.com/LegspCpd/lc/actions/runs/52676614342)
  3/3、[Build 52676614414](https://github.com/LegspCpd/lc/actions/runs/52676614414)
  18/18 与两档安装验收也成功。正式标签 `v2.19.1` 的
  [Test 52677184382](https://github.com/LegspCpd/lc/actions/runs/52677184382)
  3/3、[Build 52677184474](https://github.com/LegspCpd/lc/actions/runs/52677184474)
  18/18、[Acceptance and Release 52677347244](https://github.com/LegspCpd/lc/actions/runs/52677347244)
  6/6 全部成功，两档浏览器实际报告 `2 passed (25.8s)` / `2 passed (29.7s)`。
  发布的 36 个公开资产、两档下载安装冒烟、17/17 摘要核对与边界见
  [v2.19.1 发布说明](RELEASE_v2.19.1.md)。
- `v2.19.0` 的可选 HTTPS 管理入口功能提交为
  `ec5e11f1737081d8f6e9cca375c7514481e331ee`，经
  [Test 52671203731](https://github.com/LegspCpd/lc/actions/runs/52671203731)
  3/3、[Build 52671203698](https://github.com/LegspCpd/lc/actions/runs/52671203698)
  18/18 与 [Acceptance 52671375521](https://github.com/LegspCpd/lc/actions/runs/52671375521)
  的暂存和两档真实 Chromium 回归（默认 `2 passed (24.2s)`、rootless `2 passed
  (24.7s)`）。技术文档提交 `33540239477c872ffd91866eaccc71d0af2af755` 在
  `main` 也通过三条流水线；正式标签 `v2.19.0` 的
  [Test 52673185478](https://github.com/LegspCpd/lc/actions/runs/52673185478)
  3/3、[Build 52673185483](https://github.com/LegspCpd/lc/actions/runs/52673185483)
  18/18、[Acceptance and Release 52673355812](https://github.com/LegspCpd/lc/actions/runs/52673355812)
  6/6 全部成功。标签两档浏览器为 `2 passed (24.8s)` / `2 passed (26.1s)`，
  每档含既有流程与临时独立 `lcd` 的 TLS 1.3 HTTPS 设置、HSTS、`Secure`
  会话、刷新及同进程明文健康回归；测试显式接受自签证书。发布后两档公开资产
  下载、摘要/安装冒烟成功，Release、资产 SHA-256 与边界见
  [v2.19.0 发布说明](RELEASE_v2.19.0.md)。这项记录不把 Playwright 自签场景
  冒充为公网可信 CA、自动续期或 mTLS 实测，也没有把长期路线图标记完成。
- `v2.18.0` 的认证存活探测最终代码 `e9aba5c7261673b1870ee3f231bc5cba80b829fe`
  通过 [Test 52666863310](https://github.com/LegspCpd/lc/actions/runs/52666863310)
  3/3、[Build 52666863389](https://github.com/LegspCpd/lc/actions/runs/52666863389)
  18/18 和 [Acceptance 52667030182](https://github.com/LegspCpd/lc/actions/runs/52667030182)
  的产物校验及两档真实 Chromium 回归（`22.5s` / `26.0s`）。文档基线
  `2f0f876ac524410aaeb80317ce10cac3a5fcd1d0` 的
  [Test 52667947776](https://github.com/LegspCpd/lc/actions/runs/52667947776)
  3/3、[Build 52667947741](https://github.com/LegspCpd/lc/actions/runs/52667947741)
  18/18 与 [Acceptance 52668127323](https://github.com/LegspCpd/lc/actions/runs/52668127323)
  的产物校验及两档回归（`22.5s` / `21.6s`）也通过。正式标签
  `v2.18.0` 的 [Test 52668588175](https://github.com/LegspCpd/lc/actions/runs/52668588175)
  3/3、[Build 52668588160](https://github.com/LegspCpd/lc/actions/runs/52668588160)
  18/18、[Acceptance and Release 52668775961](https://github.com/LegspCpd/lc/actions/runs/52668775961)
  6/6 全部成功；两档发布前真实浏览器场景为 `26.0s` / `26.3s`，发布后的两档
  公开下载、摘要与安装冒烟均成功。发布资产、独立下载的 amd64 归档与安装
  脚本摘要核对见 [v2.18.0 发布说明](RELEASE_v2.18.0.md)。此前首轮探针测试
  暴露异步准入断言与真实服务器确认语义的缺口，最终通过新增 `PING` /
  `PONG` 修复，没有把失败运行记作通过；证据均为 GitHub 托管 Linux 回环与
  安装验收，不声称为真实公网或多地区节点实测。
- 分传输/分客户端流量总账与访问策略的最终 `main` 提交
  `6b8cf0c814b6deb76bbf575c5e61596f185f7ac9` 已通过三条真实托管流水线：
  [Test 52599387388](https://github.com/LegspCpd/lc/actions/runs/52599387388)
  的 Dashboard 类型检查与 Vite、Linux amd64 单元/回环测试、竞态检测及格式/
  shell/浏览器脚本检查 3/3 成功；
  [Build 52599388043](https://github.com/LegspCpd/lc/actions/runs/52599388043)
  的 dashboard 与 13 个 Linux、4 个 Android 目标共 18/18 成功；
  [Acceptance and Release 52599602253](https://github.com/LegspCpd/lc/actions/runs/52599602253)
  的测试产物核验、默认安装真实 Chromium、普通用户 rootless 安装真实 Chromium
  三个作业全部成功（`1 passed (17.3s)` / `1 passed (15.5s)`）。本次两档各自
  完成原有链接/生命周期/访问策略场景，并用安装归档里的真实 `lc`、独立 Ed25519
  身份和 gRPC 载体向回环 TCP 回声服务发送 32 KiB；在活跃会话期间关闭本地
  SOCKS，等待服务端归档已关闭会话的计数，核对 API 的载荷与开销对账及非零
  开销，再从客户端列表切回概览，点击刷新后确认总账、gRPC 传输卡片和该客户端
  行均显示真实数据。这次 `main` 推送的发布与公网复验 job 按设计跳过，最终
  发布证据另见本节顶部和正式 Release。
- 本轮真实验收先暴露了两处测试假设而非数据面错误：提交 `b181616` 在仍有
  可复用 LC-1 载体活跃时过早断言归档统计存在，rootless 浏览器截图已显示
  32 KiB 载荷和 26.1 KiB / 26 KB 开销；`c799e86` 改为先关闭独立客户端、
  让可复用会话归档，再检查服务端快照。随后 `c799e86` 两档都在等待概览总账
  时失败，因为脚本仍在客户端页点击 Refresh；`6b8cf0c` 先通过 Primary 导航
  返回概览，再验证原地刷新。两次失败均由后续公开流水线修复验证，未放宽
  非零开销或精确显示断言；也没有在本机重跑代替真实托管结果。
- 访问策略增量的最终代码 `01cd363` 已在 GitHub 托管 runner 上通过：
  [Test 52584459719](https://github.com/LegspCpd/lc/actions/runs/52584459719)
  的 Dashboard typecheck/构建、Linux amd64 全量测试、竞态检测及格式/shell/
  浏览器脚本语法检查成功（`internal/lc`、`internal/notify`、`internal/panel`、
  `internal/selfupdate` 均通过，记录层 benchmark smoke 通过，竞态检测无失败）；
  [Build 52584459622](https://github.com/LegspCpd/lc/actions/runs/52584459622)
  的仪表盘和 17 个 Linux/Android 目标构建全部成功；
  [Acceptance and Release 52584680300](https://github.com/LegspCpd/lc/actions/runs/52584680300)
  的 24 个可执行检查全部成功，3 个仅标签发布/公开产物复验 job 按设计跳过。
  默认安装与普通用户 rootless 安装分别在真实 Chromium/Playwright 中各通过
  1 个完整场景（14.0 秒 / 15.9 秒），覆盖首次管理员设置、会话刷新、创建并
  下载真实 Ed25519 身份包、访问设置表单校验、保存并发上限 `2` 与到期时间
  `2035-01-02T03:04`、真实刷新后重新进入客户端页仍保持策略、暂停/恢复、
  下载 bundle、轮换公钥与私钥材料且保留访问策略、下载新 bundle、设置已过去
  的到期时间后立即显示 `Expired`、清空日期和上限后恢复 `Unlimited` /
  `No expiry`，以及原有的第二身份搜索、筛选、撤销、传输配置、通知与清理
  断言。随后两档安装均完成卸载/清理。该记录是 `main` 推送验证；相关增量后来
  随 `v2.11.0` 一起交付，公开标签的独立证据见本节顶部及
  [DEPLOYMENT_SMOKE.md](DEPLOYMENT_SMOKE.md#v2110)。
- 访问策略的托管验证也实际失败并修正过：脚本测试一开始仍假设旧的无限制
  响应，`d476604` 使脚本随服务端状态对账；首个浏览器运行在完整刷新并重新
  进入客户端页的导航处失败，因为刷新默认回到 Overview，而测试继续查找
  Clients 行。[首个失败验收](https://github.com/LegspCpd/lc/actions/runs/52583799756)
  的两档浏览器均失败、发布 job 随依赖跳过；`01cd363` 在刷新后先等待 Overview
  并点击 Primary 导航的 Clients，再验证已保存的策略。没有把失败描述为通过。

- 多节点入口的最终代码提交 `d6889a7` 已在 GitHub 托管 runner 上通过：
  [Test 52576598858](https://github.com/LegspCpd/lc/actions/runs/52576598858)
  的 Dashboard、Linux amd64 的 Vet/单元与环回集成测试、Race detector 及格式/
  shell 检查成功；[Build 52576598915](https://github.com/LegspCpd/lc/actions/runs/52576598915)
  的 18 个构建 job 成功；[Acceptance and Release 52576823054](https://github.com/LegspCpd/lc/actions/runs/52576823054)
  的测试产物核验、默认安装真实 Chromium 验收、普通用户 rootless 安装真实
  Chromium 验收均成功。该次是 `main` 推送验证，不是版本标签发布，三个发布/
  下载公开 Release 的 job 按设计跳过。
- 多节点实现提交 `2946105` 的首轮测试实际失败：禁用节点仍可能被旧测试后端
  计为失败，及缺失子配置测试把文件名当作过长节点名。`18f467e` 让调度显式
  遵守 `disabled`（不依赖后端钩子是否为空），并给缺失配置测试明确的合法节点名；
  修复提交的 [Test 52575735952](https://github.com/LegspCpd/lc/actions/runs/52575735952)
  与 [Acceptance 52576091137](https://github.com/LegspCpd/lc/actions/runs/52576091137)
  随后通过。最终代码 `d6889a7` 还增加了真实环回集成测试：经公开的 `fleet`
  SOCKS5 监听入口尝试死端口节点并回退到健康节点，验证 TCP echo 回显与冷却
  状态；该测试在托管 Linux 的普通与竞态检测中均通过。它只验证本机环回故障
  转移，不等于真实公网、跨地区或断网恢复测试。
- 提交 `43427a3` 的 [Test 工作流运行 52573667294](https://github.com/LegspCpd/lc/actions/runs/52573667294)
  已通过：Dashboard typecheck + Vite、Linux amd64 全量测试、竞态/格式检查均成功。
  `internal/lc` 单元与环回集成测试通过，其中包含新的档位边界、认证开头/空闲
  突发、链接往返/安全拒绝、五种载体的 browser 档端到端验证。
- 同提交的 [Build 工作流运行 52573667163](https://github.com/LegspCpd/lc/actions/runs/52573667163)
  全部 18 个构建 job 成功，覆盖仪表盘与 Linux/Android 目标。
- 首轮 `f7a3cbb` 的测试失败暴露了旧测试期待 legacy 规范值为空字符串；修复后
  显式/省略 legacy 都保持原空规范值，browser 仍为显式非空值。没有通过改旧测试
  期望来掩盖不兼容。
- 以上较早记录中的“尚未发布”只描述当时状态。`f8ad5dc`（标签 `v2.11.0`）后来
  完成正式公开交付；未实现的大项仍见第 2 节，验证仅限 GitHub 托管的 Linux/
  静态 Android 交叉编译与环回测试，以及受支持的 Ubuntu runner rootless 运行，
  不含真机、真实公网吞吐、第三方审计或生产质量验证。部署时应把 `v2.11.0`
  当实验版本，而不是把其中的基础增量视为整个长期路线图已经完成。
