# 安装器、服务化与上游工程对照

本文回答三个工程问题：成熟代理项目的安装脚本实际做了什么；哪些模式适合
LC-1；哪些能力属于另一个运行边界，不该因为“上游有”就照搬进 `lc`。

资料核对日期为 2026-12-29（Asia/Shanghai）。分析对象是当日下载的三个官方
入口脚本；它们是第三方动态资料，不随本仓库分发，也没有在开发机上执行。
下文行号和哈希只对应所列快照，不保证上游以后相同。`lc` 对本机及 CI 的实际
结果见 [DEPLOYMENT_SMOKE.md](DEPLOYMENT_SMOKE.md)。

## 1. 取证范围与可复核性

| 上游脚本 | 下载地址 | 快照标识 |
| --- | --- | --- |
| 3x-ui 安装脚本 | [mhsanaei/3x-ui `main/install.sh`](https://raw.githubusercontent.com/mhsanaei/3x-ui/main/install.sh) | `main` 提交 `6eeb1918dc95d7605dcf4aefad95b877bce67f5c`；2834 行；SHA-256 `0f8de91ccfd4e09654fbd181face977dff5b2fb5185aa3703d9dfd8752b49d5f` |
| Hysteria 服务端安装脚本 | <https://get.hy2.sh/> | 1171 行；SHA-256 `7eff77a205445d5a2f846b57433369e465bb767e5c228d2f3785012a6a5f3fc5`；另记录 [apernet/hysteria](https://github.com/apernet/hysteria) `master` 为 `74e551a6d1952bfbd08a001aba11a5a5e0ea32f2`，但该提交下 `install.sh` 返回 404，因此不把发行脚本说成已核对的仓库内同一文件 |
| Docker 安装便捷脚本 | <https://get.docker.com> | 818 行；SHA-256 `c9e2607b313b7a208027fa225b9d0454e72c9ff4cd0e2c5f7a9edd8eb6a890e4`；脚本嵌入的 `SCRIPT_COMMIT_SHA=8ad27bd3ac871feabe62f1d926c4067800c1732f`，与快照时 [docker/docker-install](https://github.com/docker/docker-install) `master` 一致 |

方法是对官方应答做 `sha256sum`、`rg -n` 与有限行段阅读，区分事实、上游注释
和项目取舍。未完整审计这些数千行脚本的每个发行版分支，也不声称它们安全或
不安全。这里的结论只用于提炼安装器设计。

## 2. 3x-ui：面向完整面板的分发器

### 2.1 快照中确实存在的机制

- **发行版依赖引导。** 脚本按环境选择 `apt`、`dnf`、`yum`、`zypper`、`pacman`
  或 `apk` 等路径，准备面板/数据库/证书/定时任务等组件；安装范围明显大于
  “放一个可执行文件”。脚本也包含 systemd 与 OpenRC 的不同服务管理分支，
  例如 `rc-service`、`rc-update` 与 `systemctl`。
- **架构名归一化，而非全 Go 平台表。** 开头 `arch()` 将 `x86_64/x64/amd64`、
  `i*86/x86`、`armv8*/aarch64`、若干旧 ARM、`s390x` 映射到发行包所需名称。
  未列出的架构直接报错退出；它并不是对 Go 全部 `GOARCH` 的覆盖承诺。
- **非交互判定看 stdin，不只是看变量。** 快照第 43–50 行：显式
  `XUI_NONINTERACTIVE=1` 或 stdin 不是 TTY 时进入非交互模式，提示项改读
  环境变量或有默认值。`curl … | bash` 天然可能走这条分支；设计管道安装时
  必须让这种模式可预测，且不能让“无法提问”演化成悄悄采用弱默认值。
- **首次初始化生成随机管理面参数。** 约第 1800 行附近，缺失的 Web 基路径、
  用户名、密码可取 `gen_random_string` 的 18/10/10 字符随机值，用户显式提供
  时再覆盖；另有只允许属主读取的持久化凭据文件路径。随机隐藏路径最多是
  发现成本，不是管理认证的替代品，输出结果和文件权限同样重要。
- **下载后核对发布摘要。** 约第 2312 行起，`verify_install_artifact` 从发布
  地址取 `.sha256`、计算本地 `sha256sum`、比较失败即拒绝；脚本还识别旧资产
  没有摘要的情况。这种“可验证就严格失败关闭”的方向正确，但信任根仍是下载
  源与 TLS，摘要文件与二进制同源，不等价于独立离线签名。
- **服务安装与升级。** 脚本不只是启动一次进程，还处理 unit 写入/刷新重载、
  版本切换与失败后的服务恢复。这里的关键经验是：安装器的最后一步应是
  “服务起来且新版本可用”，出现半安装时需要明确失败，而不是无条件报告成功。

### 2.2 可借鉴与不应照搬

借鉴的是非交互契约、环境/架构归一化、中文路径以外的随机化只当附加层、
校验失败拒绝继续，以及升级后验证服务。LC-1 的 `install.sh` 同样有反向代理
后的随机 Web 路径，但它是用户级单二进制安装器，不负责数据库或后台面板依赖；
`deploy.sh` 则只用 root 能力处理 systemd 与数据目录。本仓库不把 3x-ui 的
数据库、面板、多协议套件作为 `lc` 的依赖，避免把“安装一个代理”变成默认
部署另一个庞大运维面。

## 3. Hysteria：单数据面二进制与 systemd 模板

### 3.1 快照中确实存在的机制

- **目标路径固定、安装单元小。** 默认二进制在 `/usr/local/bin/hysteria`，配置与
  unit 位于 `/etc/hysteria` 和 `/etc/systemd/system`。脚本包含二进制安装、
  示例配置与 systemd 安装功能，并有卸载/升级路径；这比“下载并执行”多了
  可查询、可停止、可卸载的服务生命周期。
- **多架构发布但脚本映射更窄。** `uname -m` 映射包含 386、amd64、arm、
  arm64、s390x、loong64 等；快照第 433–434 行把 `mips/mipsle/mips64/mips64le`
  都映射到同一个 `mipsle` 发布资产。这是上游脚本的选择，不是 Go 本身的
  所有 MIPS 端序能力表；LC-1 保留 Go 工具链真实支持的独立架构与端序。
- **环境前提显式检查。** systemd 检查 `/run/systemd/system` 或 init，支持
  `FORCE_NO_SYSTEMD=1/2`；root 检查有 `FORCE_NO_ROOT=1`。这些覆盖开关能诊断
  容器/非标准环境，但也意味着调用者可以绕过安全前提，不能把它们当普适支持。
- **版本与本地文件安装。** 支持从官方 GitHub Releases 选择版本或本地文件，
  并处理已安装版本、强制重装与 Hysteria 1/2 安装差异。注意“上游发布过”
  与“本机已核对就是该发布”是两件事：该快照的二进制下载路径中未见类似
  3x-ui 的本地 SHA-256 比较，因此本仓库不学习这种省略，仍对下载文件做
  发布摘要核对。
- **QUIC 服务所需权限更大。** systemd 模板含
  `CAP_NET_ADMIN CAP_NET_BIND_SERVICE CAP_NET_RAW` 的 bounding/ambient 集合，
  示例配置含随机生成密码与伪装目标。这些权限是 Hysteria 的 UDP/QUIC 与
  内核网络能力需求，不应成为纯 TCP 的 LC-1 默认权限。

### 3.2 对 LC-1 的边界含义

LC-1 的 systemd 单元只给绑定低端口所需的 `CAP_NET_BIND_SERVICE`，不授予
`CAP_NET_ADMIN`/`CAP_NET_RAW`，也不把完整根文件系统变成可写。Hysteria
展示的是独立数据面 + 系统服务的清晰拆分；这一点已体现在 `deploy.sh` 中。
协议上，QUIC 的 UDP 与握手可观察性见 [RESEARCH.md](RESEARCH.md) 第 5、6 节，
不能把 Hysteria 的部署方式当作 LC-1 抗阻断的证据。`lc v2.9.0` 自身也可选
QUIC/UDP 载体：需要同时在防火墙和安全组放行 `lcd` 的 TCP 与 UDP 端口；它不需要
内核模块、`CAP_NET_ADMIN`、IP 转发或 root，也不会自动配置防火墙/NAT 穿透。若
只放行 TCP，面板仍可运行但 QUIC 客户端无法握手；若只放行 UDP，则四种 TCP 载体
均不可用。UDP 被限速或封锁时它不保证连通，且“外层 UDP”不意味着内层 UDP 关联
不再重传或不会队头阻塞。部署时不需要、也不会下载运行 Hysteria 的二进制。

## 4. Docker 官方便捷脚本：主机配置与生产边界

已核对快照的文件头直接声明：它不是生产环境推荐安装方式，应阅读官方手册；
需要 root/sudo，自动配置包源，安装依赖不逐项征求同意，默认安装最新稳定组件，
可能带来未预期的主版本升级，而且并非为升级已有 Docker 而设计。

脚本支持 `--dry-run`、`--version`、`--channel`、`--mirror`、`--setup-repo`、
`--no-autostart` 等选项；第 332–337 行在可用时用
`systemctl enable --now docker.service` 自动启用并启动守护进程。它管理的是
宿主机容器运行时，不是某个代理服务本身。

LC-1 当前没有这层需求：`lc` 是自带 Web UI、文件存储与双协议数据面的单个
Go 二进制，`lcd` 不依赖容器引擎、外部数据库或消息队列。强制使用 Docker
只会扩大安装前提。CI 的“发布安装 smoke”是在 GitHub 托管 Ubuntu runner 上用
`deploy.sh` 安装正式 release、真实启动 systemd、验证 `lc version` 与
`/api/health` 后清理，并不使用 Docker，也不代表所有 Linux 发行版都得到了
同等运行时验证。

## 5. 三种上游模式与 LC-1 的分工

| 维度 | 3x-ui | Hysteria 安装脚本 | LC-1 |
| --- | --- | --- | --- |
| 交付主体 | 面板与多种组件的完整分发 | 数据面二进制 + systemd 配置 | `lc`、`lcd` 单二进制；可选 `webui` 静态资源 |
| 依赖 | 随发行版和面板需求准备较多组件 | 下载运行时，主要依赖内核/服务管理器 | 运行时不需要数据库、Docker 或外部代理；下载器需要常见 shell/下载/解包/校验工具 |
| 平台 | 面向其发行包体系的架构映射 | Linux + 明确列出的映射 | Linux 13 架构可发布；Android 4 ABI 交叉编译并静态检查，不能装 systemd |
| 管理面 | 首次生成管理参数，安装后提供面板 | daemon 配置文件 + systemd 模板 | 首次访问 Web 设置管理密码；`lc` 提供本地代理入口，`lcd` 提供 systemd 网络服务 |
| 校验 | 快照中对下载产物核对 `.sha256` | 快照下载路径未见本地摘要比对 | 安装/部署每个发布归档先对固定版本 `SHA256SUMS` 做校验，失败即停止 |
| 特权和隔离 | 按组件需要 | 网络能力需求包含 `CAP_NET_ADMIN`、`CAP_NET_RAW` | systemd 仅绑定能力、独立非登录用户、`0077` 权限与只读系统视图；无额外网络能力 |
| 自动化验证 | 脚本提供安装/服务检查与恢复逻辑 | 安装、升级、卸载、systemd 分支 | CI 做原生测试、静态/交叉构建、打包，再由真实 release 安装 smoke 验证端到端路径 |

结论不是“LC-1 比成熟项目更强”，而是边界不同：成熟项目解决了大量组件
部署问题；LC-1 仍是一个实验性单文件代理，当前目标是把单二进制的安装、
服务化、升级验证、多语言 Web 操作面做可靠，并明确说明没有实现的东西。
后续如新增功能，优先保持这一职责边界，仅引入有测试和恢复路径的必要依赖。

## 6. LC-1 的实现：同一可执行文件，两个部署档位

`v2.10.0` 把“如何运行”从二进制本身拆成两个明确的运维档位。它不是再引入一个
代理内核或一份协议实现：两者使用相同的 `lc`/`lcd` 归档、相同的校验和及 LC-1
会话；差别在入口脚本、进程权限、路径、端口和生命周期管理器。

| 维度 | root-assisted（`scripts/deploy.sh`） | rootless（`scripts/deploy-rootless.sh`） |
| --- | --- | --- |
| 调用身份 | 管理员通过 `sudo` 执行部署脚本 | 普通登录用户直接执行，脚本与 `lc-user` 都拒绝 UID 0 |
| 安装位置 | `/usr/local/bin/lc`、`lcd`；系统侧 helper 不随装 | `~/.local/bin/lc`、`lcd`、`lc-user` |
| 数据/配置 | `/var/lib/lc`、`/etc/lc/lc.env`、`/etc/systemd/system/lc.service` | XDG 数据/状态/配置目录和 `${XDG_CONFIG_HOME}/systemd/user/lc.service` |
| 进程权限 | 专用无登录账户 `lc`，只加 `CAP_NET_BIND_SERVICE` 及 systemd 最小权限限制 | 调用者自己的普通 UID，不加任何 capabilities，无系统级 unit |
| 依赖处理 | 可调用发行版包管理器补齐下载/校验工具 | 缺 `curl`/`wget`、`tar`、SHA-256 工具时明确退出，**不调用 sudo** |
| 默认端口 | 公网 TCP+UDP/QUIC `443`，回环面板 HTTP `2095` | 公网 TCP+UDP/QUIC `8443`，回环面板 HTTP `2096`；端口均 ≥1024 |
| 启停 | `systemctl … lc.service` / `journalctl -u` | 可用的 `systemctl --user` 优先；否则普通后台进程，用 `lc-user` 管理 |
| 开机行为 | 系统 unit，开机由 init 管理 | user unit 通常登录拉起；无人登录开机需管理员配置 linger；无 user systemd 时背景模式重启后须手工 `lc-user start` |

两种档位可在同一主机共存：路径、管理端口、中继端口与服务标识不同，默认不共享
状态或密钥。rootless 启动入口校验 `LC_PROFILE=rootless`、非 UID 0 与端口，并在
读取持久化中继配置后再次检查，避免环境覆盖绕过限制。两个档位的管理面板默认
仍只监听回环明文 HTTP，自定义中继 TLS 证书通过环境文件指定，证书信任与传输
配置的现有边界没有因部署档位而改变。`v2.19.0` 增加可选的独立 HTTPS 管理入口：
`LC_PANEL_TLS_LISTEN` 默认空，非空时同进程启动额外 TLS 1.3 listener，可配
`LC_PANEL_TLS_CERT`/`LC_PANEL_TLS_KEY` 或复用中继证书；rootless 档同样要求该
端口 ≥1024，明文回环入口仍运行。`v2.20.0` 可用 `LC_PANEL_TLS_CLIENT_CA`
在该 HTTPS 入口要求可信客户端证书，这不会保护明文回环端口或中继。两安装器
只在首次生成的环境文件中加入空项，不覆盖旧环境、不自动改防火墙；它是直接
TLS 入口基础，没有证书自动签发/续期或跳转。`v2.21.0` 的
`LC_PANEL_TLS_RELOAD_SECONDS=` 同样只预置空值；手工设为 `1..86400` 后，运行中
的 `lcd` 才按秒轮询显式独立面板证书/私钥和/或显式客户端 CA，默认关闭。
复用中继证书不是显式管理证书，不会被轮询更新；轮询失败保留旧快照，不保证
跨文件代际一致，不影响已建立的连接。它不构成自动证书运维或实时撤销，见
[PANEL_HTTPS.md](PANEL_HTTPS.md) 与 [PANEL_MTLS.md](PANEL_MTLS.md)。
`v2.51.0` 的 `LC_LOGIN_THROTTLE_FAILURES=` 与 `LC_LOGIN_THROTTLE_SECONDS=` 同样
只在新安装的环境文件中预置空值（对应 `-login-throttle-failures` /
`-login-throttle-seconds`）；空值分别回退到 `0`（关闭）与 `300`。手工把
failures 设为 `1..100` 后才开启按账户名的连续失败节流，此时 seconds 须为
`1..86400`，否则 `lcd` 拒绝启动。节流表只在进程内存、最多 1024 键、重启
清空，不持久化、不按 IP 计数；它是默认关闭的实验性减速带，不替代 HTTPS、
可信隧道或防火墙，详见 [DASHBOARD.md](DASHBOARD.md#管理员登录失败节流v2510实验性)。
部署档位会出现在健康/概览与 Web 运行条，见
[DASHBOARD.md](DASHBOARD.md)。

rootless 的安装器只引导首装需要的公网地址与两个端口、校验/安装二进制并启动；
传输、客户端、整形与通知在面板管理，自定义中继证书路径仍在环境文件配置；
可选的 HTTPS 面板项也由管理员手工加入环境文件，不在浏览器上传。它拒绝
把 HOME、临时/系统目录、指向这些位置的符号链接、与二进制/配置重叠的路径或
带无关文件的目录接管为数据/状态目录；`lc-user uninstall` 只在停机成功并验证
`.lc-rootless-install` 标记后删除本安装器拥有的目录和其同名二进制。重跑安装器
替换三个用户态文件、保留已有状态与配置、沿用既有管理器并检查健康。
面板下载的客户端 bundle 会把非默认中继端口写进 `server` URL，同时把
`tls.server_name` 保持为不带方括号的裸主机名，因此 rootless 的默认 `:8443`
不会误连到 `:443`，证书名称校验也不混入端口。该行为由同进程 API 测试、下载后
解包校验及真实 Chromium 启动已安装 `lc` 的回环 gRPC 场景分别验证；仅适用于
bundle 生成，不改变独立 `server.json` 或手写配置的兼容语义。
完整命令、取消安装/升级语义和安全边界属于用户契约，以 [README.md](../README.md)
的 rootless 章节为准；不把“无 root”表述为恶意同 UID 进程隔离或无日志、无网络
痕迹的匿名性。与上游对照的意义是采用成熟的**分用户安装、权限与端口最小化、
幂等重部署和可见的服务管理**模式，而不是声称 LC-1 已实现上游的完整面板或
抗审查能力。

## 7. 相关文档

- [README.md](../README.md)：用户安装、发布资产与限制。
- [DEPLOYMENT_SMOKE.md](DEPLOYMENT_SMOKE.md)：公开 release 的系统服务冒烟细节。
- [RESEARCH.md](RESEARCH.md)：协议设计和 GFW 测量文献；研究不是对 LC-1 的检测结论。
