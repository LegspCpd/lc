# lc v2.21.0 — 可选的管理面板证书与客户端 CA 轮询重载

发布日期：2026-12-30。这是默认关闭的实验性管理面增量，不是自动 PKI、ACME、
集群证书同步器或实时访问撤销系统。默认回环明文管理入口、LC-1 中继、数据面
传输和客户端 bundle 均未改变。

## 为什么增加这一层

`v2.19.0` 的可选 HTTPS listener 和 `v2.20.0` 的可选 mTLS 都只在 `lcd` 启动时
读取管理证书/客户端 CA；更新它们通常要重启服务，连带打断使用同一进程的
其他连接。`v2.21.0` 允许管理员显式开启周期轮询，在进程不重启的情况下让后续
TLS 握手使用重新校验过的显式管理证书和/或客户端信任包，并在本轮读到无效
材料时保留上一份有效快照。

## 配置与行为

先按 [PANEL_HTTPS.md](PANEL_HTTPS.md) 启用 HTTPS listener；需要客户端证书
门禁时再按 [PANEL_MTLS.md](PANEL_MTLS.md) 设置显式 CA。轮询间隔用
`-panel-tls-reload-seconds` 或 `LC_PANEL_TLS_RELOAD_SECONDS`，单位秒。

```sh
# 三份路径可以是部署者自行管理的任意受控路径；rootless 使用本用户路径。
lcd \
  -panel-tls-listen 0.0.0.0:9443 \
  -panel-tls-cert /path/to/panel-fullchain.pem \
  -panel-tls-key /path/to/panel-key.pem \
  -panel-tls-client-ca /path/to/admin-client-ca.pem \
  -panel-tls-reload-seconds 30
```

- 空环境值等同于未设置，默认 `0` 不启动轮询 goroutine、不周期读文件。非零值
  必须是整数且在 `1..86400`；非法整数、负数或越界值启动失败。非零间隔要求
  HTTPS listener 已开启，并且至少显式配置成对的独立管理证书/私钥或显式
  客户端 CA。只指定监听而复用中继证书、没有显式管理材料时，启用轮询会被拒绝。
- 显式独立管理证书/私钥必须成对且可读、可配对，候选叶子证书在读取时须处于
  有效期内。显式 CA 使用原有严格校验：仅允许有效 PEM CA 证书块，满足 CA
  基本约束、`keyCertSign` 且当前有效，不合并系统根。启动时配置非法仍直接失败，
  轮询不会掩盖初始配置错误。
- 开启后每到间隔重新读取本轮启用的显式材料。所有启用项都通过读取和校验后，
  才以一次指针替换发布新 TLS 配置快照；本轮任何一项失败都不安装新内容，保留
  上一份完整快照并记录错误，下一间隔重试。这保证的是**单轮候选的发布开关**，
  不是文件系统事务或证书代际匹配：如果新服务器证书与旧 CA 在各自文件中均
  合法，轮询可能短暂发布这种跨代组合，待后续文件到位再收敛。需要严格同步
  切换的部署必须在外部协调停写与替换，不能把秒级轮询当同步屏障。
- 只复用中继证书、仅显式配置 CA 并开启轮询时，只重载客户端 CA；中继服务器
  证书（以及共享到管理入口的启动时证书）不会随之更新或让中继断开。要轮换
  管理入口服务器证书，须使用显式独立管理证书/私钥并配置轮询。没有显式 CA
  时，重载独立证书不改变 mTLS 是否启用。管理面与中继是否共享路径由部署者
  决定，轮询不会修改中继 `TLSConfig`。
- 快照替换只影响之后的新 TLS 握手，已经建立的连接不被主动关闭。将签发 CA
  从信任包移除后，只持有旧客户端证书的新握手会被拒绝，既有 TLS 连接和其
  管理会话不会因此立即失效。没有 CRL、OCSP、按叶子证书的实时拒绝列表、证书
  生成/签发/自动续期、密钥生成或提前到期告警；旧材料若已过期且没有有效的
  新快照，新握手由标准 TLS 校验自然失败。
- 没有 inotify/文件监视、管理 API、管理页面操作、SIGHUP、状态接口或切换 ACK。
  管理员应通过外部监控确认新握手使用预期证书、旧客户端按计划被拒，并为失败
  的原子替换保留可诊断日志与回滚材料。轮询的错误日志可能每个间隔重复。

两种部署安装器只为新安装的环境文件新增空 `LC_PANEL_TLS_RELOAD_SECONDS=`，
不覆盖旧环境、不签发或替换任何证书、不自动修改防火墙。运维语义、配置例子与
限制详见 [PANEL_HTTPS.md](PANEL_HTTPS.md#可选的显式证书ca-轮询v2210)。

## 实现范围

功能提交 `6b896d2d363670f985bf9e1345415a8f5f1ebafb` 增加
`internal/panel/tls_reload.go` 与 `internal/panel/tls_reload_test.go`，并修改
`internal/panel/bootstrap.go`、`internal/panel/app.go`、`cmd/lcd/main.go` 与
两种部署脚本。管理监听继续使用标准库 `crypto/tls` 和 TLS 1.3；轮询器只管理
显式配置的独立管理证书/私钥与客户端 CA，不改变管理员认证、会话、CSRF、配额、
数据面、SOCKS5、传输统计、Webhook 或客户端配置。

后续测试修正提交：`0b499b2` 补齐无 listener 时的 reload 配置拒绝用例；
`046dfbc` 让端到端原始 TLS 探针在收到完整 HTTP 响应头后结束而不等 FIN；
`6ec89205e2b56993b21f23e08dd1b0115a98b97d` 修正该探针从 `node:tls` 取连接
函数。最终功能提交的全绿证据如下。

## 功能提交的托管验证

全部构建、Go 测试与真实安装验收只在 GitHub Actions 的 Ubuntu runner 执行；
本机只做格式、语法及 diff 静态检查。提交 `6ec8920` 的 `main` 推送结果：

| 工作流 | 实际结果 |
| --- | --- |
| [Test 52688731840](https://github.com/LegspCpd/lc/actions/runs/52688731840) | 成功，3/3：Dashboard typecheck + Vite、Linux amd64 Go 测试（含 vet）、竞态/格式/脚本及浏览器测试语法。新增真实回环 TLS 测试覆盖默认/非法配置拒绝、独立证书与显式 CA 校验后切换、旧客户端拒绝与新客户端/新服务器序号成功、损坏替换保留上一快照、修复后可继续切换，以及复用中继证书时仅显式 CA 随真实定时器重载。 |
| [Build 52688731841](https://github.com/LegspCpd/lc/actions/runs/52688731841) | 成功，18/18 个控制台及 Linux/Android 构建作业。Android 只验证交叉构建与归档；本功能没有 Android 运行验收。 |
| [Acceptance and Release 52688935928](https://github.com/LegspCpd/lc/actions/runs/52688935928) | 成功；暂存产物验证、默认与 rootless 两档真实安装及 Chromium 均通过。默认 `4 passed (33.4s)`，rootless 普通用户 `4 passed (32.3s)`。此为非标签 `main` 运行，发布与公开产物下载作业按设计跳过。 |

两档原有用例继续覆盖明文管理面、HTTPS、mTLS 与客户端 bundle/传输；各档第四
个用例使用刚安装的 `lcd` 和临时目录，实际同时运行中继、明文管理面和带 mTLS
的独立 HTTPS 管理面，设置一秒轮询。OpenSSL 现场生成两代独立服务器证书及
两代私有客户端 CA；测试先以 Node 原始 TLS socket 核对第一代可信握手与服务端
证书序号，再让真实 Chromium 携带第一代客户端证书打开首次设置页。此后只逐个
原子重命名磁盘文件，不发信号或重启进程：第二代客户端最终收到新握手且证书
序号等于第二代服务器证书，第一代客户端的后续握手被拒，新的 Chromium 上下文
携带第二代客户端证书仍可打开首次设置页；同进程明文健康接口保持 200 且不带
HSTS。测试清理子进程、上下文与临时目录。它验证最终收敛和两档控制面行为，
不把临时自签证书、一次成功切换或有限等待窗口当成精确切换时延、公网 CA、
已有连接强制撤销或第三方安全审计。

## 正式标签与公开产物

包含本说明的文档提交 `13c2e336f6be81bda0ddd866aaeee12ea26003d7` 先通过
`main` 的 [Test 52690342184](https://github.com/LegspCpd/lc/actions/runs/52690342184)
（3/3）、[Build 52690342228](https://github.com/LegspCpd/lc/actions/runs/52690342228)
（18/18）及 [Acceptance 52690512888](https://github.com/LegspCpd/lc/actions/runs/52690512888)
（默认与 rootless 安装验收均通过；非标签运行按设计不发布），随后才创建带说明
的标签对象 `89763ec4c34ee6ddc78097702d4496ef4ac608dd` 并推送 `v2.21.0`。
标签指向上述提交，未把较早功能提交的测试结果当作最终文档/标签状态的替代。

标签触发的独立结果全部成功：

| 标签工作流 | 实际结果 |
| --- | --- |
| [Test 52690919534](https://github.com/LegspCpd/lc/actions/runs/52690919534) | 3/3；对标签提交重新执行 Dashboard 检查、Linux Go 测试与竞态/格式/脚本/E2E 语法。 |
| [Build 52690919634](https://github.com/LegspCpd/lc/actions/runs/52690919634) | 18/18；控制台及 17 个 Linux/Android 目标产物构建成功。 |
| [Acceptance and Release 52691085332](https://github.com/LegspCpd/lc/actions/runs/52691085332) | 6/6；测试后暂存安装验收、标签发布、公开归档下载验证全部成功。标签基线的默认实例 `4 passed (28.2s)`，rootless 普通用户实例 `4 passed (36.1s)`。 |

公开 [v2.21.0 Release](https://github.com/LegspCpd/lc/releases/tag/v2.21.0)
于 2026-12-30 06:04:12 UTC 发布，非草稿、非预发布。下载清单包含 17 个 Linux/
Android 目标归档、各归档的独立 `.sha256`、汇总 `SHA256SUMS` 及 `install.sh`，
共 36 个资产。发布后的两个独立作业均实际从公开 Release 下载、验证版本与校验和、
安装并清理：root 配置完成 systemd 启动、回环认证边界、健康检查、幂等重部署和
自更新到同版的快速验证；普通用户配置确认无 root、无低端口、systemd user
服务健康并成功卸载。可用 `gh release download v2.21.0 -R LegspCpd/lc` 获取。

另从公开资产下载 `lc-linux-amd64.tar.gz`、独立校验文件及 `SHA256SUMS`，本机
核对两者均为
`77bca58cfe0d9a8cc84713c7413ffc66305bb1db49494ae2e0848b43fd837282`。
归档内二进制在 Actions 日志报告为
`lc v2.21.0 (13c2e336f6be81bda0ddd866aaeee12ea26003d7, built 2026-12-30T05:59:46Z, go1.24.13)`；
`lcd` 报告相同版本、提交和构建时间。Android 仅交叉构建和归档，Linux 其他架构
仅构建，不等于已在每种架构真机验收；本版运行时验收范围仍是 Ubuntu amd64 的
两项安装及真实 Chromium，以及上述公开归档两档 Linux amd64 冒烟测试。
