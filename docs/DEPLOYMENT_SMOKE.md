# 发布安装、冒烟与证据边界

本文记录 `lc` 的交付验证方式，以及某次流水线实际证明了什么、没有证明什么。
执行环境始终是 GitHub Actions 的一次性 Linux runner，不在维护者本机构建或
运行目标二进制。定义见 [Test](../.github/workflows/test.yml)、
[Build](../.github/workflows/build.yml) 与
[Acceptance and Release](../.github/workflows/acceptance.yml)；
安装器与服务化设计见 [DEPLOYMENT.md](DEPLOYMENT.md)。

## 1. 每次提交/标签先过哪些门

- **Test** 独立于构建和发布：Node 22 按 `package-lock.json` 执行 `npm ci`、
  TypeScript 类型检查和 Vite 构建；Ubuntu amd64 上用 Go 1.24.x 运行
  `go vet ./...` 与完整单元/回环集成测试；另一作业运行 `gofmt`、`go test -race`、
  脚本语法、Playwright 测试文件的 `node --check` 和记录层微基准。Test 的失败
  不会被构建或发布掩盖。`v2.10.0` 起脚本语法门还检查 `deploy-rootless.sh`
  与 `lc-user`，Go 测试断言合法档位值的健康上报并拒绝未知档位。
- **Build** 在 push 到 `main`、推送标签或手动触发时构建控制台，并只交叉编译
  17 个组合的 `lc` 与 `lcd`，每个组合上传一个 `release-<goos>-<goarch>` artifact。
  13 个 Linux 目标 `CGO_ENABLED=0`；Android 使用 Ubuntu runner 的 NDK clang、
  API 24、`CGO_ENABLED=1` 外部链接，四个 ABI 为 `arm64/arm/amd64/386`。矩阵不
  执行目标二进制；Android 的静态检查留给后续安装验证。
- **Acceptance and Release** 由成功完成的 Build 运行触发，并锁定其
  `head_sha`。`stage` 只在该 Build 为 push、提交的 Test 已成功时继续；它下载
  该 Build 的 34 个二进制，运行当前提交的 `scripts/package-release.sh` 生成
  暂存归档与校验清单。PR 或失败的 Build 不会进入发布链。

## 2. 标签的打包与发布

打包阶段产生 17 个 `lc-<os>-<arch>.tar.gz`、17 个同名独立 `.sha256` 和一个汇总
`SHA256SUMS`，共 35 个受校验文件；自带 `lc`、`lcd`、`README.md`、`LICENSE`
与运维手册的归档不包含安装脚本。`v2.50.1` 起只附带与当前发布版本号精确对应
的 `docs/RELEASE_<version>.md`，不装入历史发布说明；打包脚本强制归档成员不超过
64 项，使已发布的 `v2.50.0` 自更新器也能读取更新的归档。暂存目录另放一份未经 `SHA256SUMS` 覆盖的
`scripts/install.sh`，供浏览器验收的本地 HTTP 服务模拟自包含 Release 下载。

`browser-e2e` 同时是标签发布前的门槛。它下载该标签的 staging artifact，以
Playwright 1.52 的 Chromium 在 Ubuntu 24.04 上运行真实浏览器流程：

1. 通过 staging 的安装器执行 `scripts/deploy.sh`，**只传版本与本地下载地址**，
   服务名、二进制/环境/数据/unit 路径、主机端口全部使用默认值。
2. 断言 `/usr/local/bin/lc`、`/usr/local/bin/lcd`、`/etc/lc/lc.env`、
   `/etc/systemd/system/lc.service` 与 `LC_RELAY_LISTEN=:443`、
   `LC_PANEL_LISTEN=127.0.0.1:2095`；systemd 服务应为 active，版本精确匹配标签，
   `/api/health` 正常，未登录 `/api/overview` 在 401 边界内。
3. Chromium 从 `http://127.0.0.1:2095` 打开管理面，验证短密码/不匹配密码、
   初始化、刷新仍保持登录、错误密码与正常登录；概览与安全响应头展示；创建
   `E2E laptop` 与 `E2E phone`，暂停/启用/轮换/搜索/标签筛选/永久撤销；当前
   `main` 还检查访问设置的无限制默认值、越界提示、并发上限与未来到期的应用和
   刷新保留、轮换后保留、设为已到期及清除限制；拦截下载的 bundle `.zip`，用
   Python `zipfile` 核对成员恰为
   `README.txt`、`ca.pem`、`client.json`、`client.key`，且不是空包或损坏文件。
4. 在面板切换到 gRPC 载体、Firefox 指纹和有限整形参数，验证 API 成功提示、
   刷新后的值仍一致。随后在真实浏览器中轮换并下载该客户端的最新 ZIP bundle，
   用 Python `zipfile` 解包到临时目录；断言客户端配置的 gRPC 模式、`server_name`
   为不带方括号的裸主机名，以及 URL 的实际端口（默认安装为 HTTPS 443，
   rootless 为非默认 8443）。只把 bundle 中的 SOCKS 监听改为临时回环端口后，
   启动**已安装的 `lc` 客户端进程**，经 gRPC 对临时本地 TCP 回声服务发送
   32787 字节并逐字节核对回显。
5. 回显核对后测试先确认客户端进程仍在运行，再正常终止它；仅关闭本地 SOCKS
   连接不会结束可复用的多路复用载体。随后轮询概览 API，直到 `grpc` 的
   已接受会话为一、当前活跃会话为零，且已归档的有效载荷收发均为 32787 字节、
   认证记录两个方向均更大；断言总账及客户端条目的有效载荷、记录与开销对账，
   且开销非零。在 Chromium 从客户端列表切回概览并点击刷新，验证总账本两个方向都显示 `32 KB`、
   开销/认证记录明细非零、已选择的 `gRPC` 传输行标为 active 且归档后的有效
   载荷、开销计数已显示，客户端列表的合计与开销也非零。失败信息附带最后一次
   计量快照，便于区分客户端尚未停止和计数不一致。这里的行样式表示当前
   选择的传输模式，活跃会话语义以 API 的 `active` 为准。`finally` 总会终止
   客户端、关闭回声
   服务并移除临时目录；失败时仍上传 Playwright 报告。这里证明的是默认安装
   与 rootless 安装各自的一次本机 gRPC/TCP 回环数据面传输，不把浏览器当作
   密码学实现证明。
6. 回到面板复制连接命令并读回系统剪贴板；最后退出并再次登录。
   同一场景还检查生命周期通知卡片：初始投递关闭、未保存更改状态、拒绝非
   HTTPS 地址、保存带令牌的 `https://hooks.example.test/…` 后只显示脱敏端点、
   刷新后仍保持启用且不回显令牌、停用后目标保留、移除后恢复未配置。浏览器
   只访问本机管理面，不向该示例域名投递任何事件。
   测试监测 `pageerror`、控制台异常和意外的 5xx 响应，并在失败时保留
   Playwright 截图/trace 报告；trap 与“总是运行”的上传步骤负责清理默认
   systemd 服务、`lc` 账户、unit、环境、数据与临时二进制。

该浏览器测试证明的是所测 Chromium 下的默认安装和管理 UX，以及第 4、5 步
那一个已安装 `lc` 进程到本地回声服务的真实数据面场景；不代替其他传输、真实
公网或高延迟网络、不同浏览器的渲染兼容性或安全审计。测试的固定密码只存在于
一次性 runner。

`v2.10.0` 起同一阶段增加 `rootless-e2e`，与 systemd 浏览器作业并行。它不申请
管理员权限安装 lc，而是以 GitHub 托管 Ubuntu runner 的普通用户、只传 staging
版本与本地 Release 地址，执行 `deploy-rootless.sh`（默认 XDG 路径、端口、UID、
管理器，不传路径覆盖）：

1. 断言没有创建 `/etc/lc`、`/var/lib/lc`、`/usr/local/bin/lc*` 或系统级
   `lc.service`；用户二进制/脚本存在，数据/状态目录为 0700、环境文件为 0600，
   配置是 `LC_PROFILE=rootless`、`:8443` 与 `127.0.0.1:2096`，版本精确匹配。
2. 运行依赖用户 systemd 或背景模式：前者检查用户 unit 的 rootless ExecStart、
   `NoNewPrivileges`、`RestrictSUIDSGID`、`CapabilityBoundingSet=~` 与 active；
   这里 `~` 只是把内核 bounding **掩码**恢复为全集，避免非特权 `systemd --user`
   为收窄掩码调用 `PR_CAPBSET_DROP` 时失败；普通用户的 effective/permitted
   capabilities 仍为空，unit 不申请任何能力，也不包含会触发内核能力收窄的
   `ProtectKernelModules`。后者检查 PID 属于当前普通用户、
   进程名 `lcd`、日志含 `profile=rootless`，且没有用户 unit。两种分支都断言
   健康为 `status=ok, profile=rootless`、未登录概览 401、TCP 与 UDP 8443
   均有监听套接字，且 `lc-user logs` 可读。它不把 Playwright 安装所需的浏览器
   系统依赖当作 lc 安装器的提权。
3. E2E 同一真实 Chromium 场景以 `E2E_EXPECTED_PROFILE=rootless` 打开
   `http://127.0.0.1:2096`，额外断言运行条显示 “Rootless user”；其余仍是管理员
   初始化、客户端生命周期、访问设置、bundle、传输持久化与通知表单边界。
   安装作业把 rootless 的 `lc` 路径传给浏览器作业；下载最新 bundle 后验证
   URL 带实际非默认端口 `8443` 而 `server_name` 仍是裸主机名，并以该普通用户
   的 `lc` 进程经 `:8443` 的 gRPC 完成同样的 32787 字节回环传输、API 对账与
   界面断言。这同时回归非默认端口 bundle 缺陷，且不要求 root 特权或修改默认
   8443/2096 端口。
4. 用 `lc-user stop` 确认状态非活动且健康端点不再应答，再 `lc-user start`
   等待同一安装重新健康；最后 `lc-user uninstall` 并检查二进制、脚本、环境、
   unit、状态目录、数据目录和本用户 `lcd` 进程全部清除。失败时上传报告并尝试
   清理这个一次性用户环境。其他 Linux 架构和 Android 不在这个真实运行范围内。

`v2.19.0` 起两档 Playwright 验收还会各自自动运行第二个独立场景：使用刚安装
的 `lcd` 在临时目录同时启动中继、回环明文管理面和额外的 HTTPS 管理监听，
由真实 Chromium 打开临时自签 HTTPS 地址完成首次设置、检查 TLS/HTTP2、HSTS、
`Secure` 会话 Cookie、刷新保留与版本/档位显示，并核对同进程明文健康接口仍
可用且不带 HSTS。`v2.20.0` 起每档还各跑一个独立临时 mTLS 场景：以 OpenSSL
生成专用 CA 与客户端身份，验证持证请求可用、无证请求失败，以及 Chromium
出示客户端证书后完成首次设置与刷新；同进程明文健康接口仍可用。它不修改
系统安装的默认回环明文端口或防火墙，也不验证公网证书签发/续期或长期公网
暴露；边界见 [PANEL_HTTPS.md](PANEL_HTTPS.md) 与 [PANEL_MTLS.md](PANEL_MTLS.md)。

`v2.21.0` 起两档各再跑第四个独立 Playwright 场景。它用 OpenSSL 现场生成两套
独立自签服务器证书/私钥、两套专用客户端 CA/客户端身份，以刚安装的 `lcd`
同时运行临时中继、回环明文和显式 HTTPS + mTLS listener，并设置轮询间隔一秒。
测试先以原始 Node TLS socket 确认第一代客户端和服务器证书序号，再让真实
Chromium 携带第一代客户端证书打开首次设置页；随后只逐个原子重命名磁盘上的
证书、私钥与 CA 文件，不发送信号、不重启 `lcd`。它等待第二代客户端收到第二轮
健康响应且服务器证书序号确实改变，确认第一代客户端之后的新握手被拒、同进程
明文健康接口仍为 200 且不带 HSTS，并让新的真实 Chromium 上下文携带第二代
证书打开首次设置页。探针只把完整健康响应头、可信握手和服务器证书序号当证据，
不依赖对端 FIN；`finally` 清理子进程、浏览器上下文与临时目录。这个场景证明
两档安装下显式证书/CA 的最终收敛与控制面可用性，不证明跨文件事务一致、精确
切换时延、自动签发/续期、CRL/OCSP、已有连接被强制断开或公网 PKI 运维。

`v2.51.0` 起两档各再自动运行一个独立 Playwright 场景（`e2e/tests/login-throttle-panel.spec.js`）。
它用刚安装的 `lcd` 显式传入 `-login-throttle-failures 3 -login-throttle-seconds 3`，
在临时目录和空闲回环端口启动明文面板；真实 Chromium 完成首次设置并登出后，
确认前两次错误口令仍显示原有失败提示，第三次起显示节流提示；再用正确口令
确认锁定期间仍被拒且浏览器没有会话 Cookie，并通过同源请求核对 `429`、
整数秒 `Retry-After`、通用错误体且无 `Set-Cookie`。等待固定锁定窗口到期后，
正确口令可登录，且 `/api/auth-audit` 最新记录为成功、此前恰有两条 `401`
与三条 `429` 失败（均为 `Primary administrator`、无角色/内部 operator、不含
任何口令）。它只覆盖两档安装下默认关闭开关被显式打开时的主管理员路径，
不替代 Go 单测对命名/未知/非法名隔离、容量淘汰、选项校验与落盘失败不重置
的覆盖；不证明抗分布式猜测、抗重启、持久锁定或对已知账户名的拒绝服务防护。

只有 staging、`browser-e2e` 与 `rootless-e2e` 均成功，且标签匹配 `v*` 的
`publish` 才运行：校验归档后创建/更新 GitHub Release，上传上述 35 个受校验文件
和安装器源码附件。含连字符后缀的标签按 prerelease 发布；正式标签更新 `latest`。

`published-install` 在发布后运行，使用公开资产而不是构建目录里的暂存文件：

1. 等到该标签的 Release 出现 `SHA256SUMS` 后，把公开归档安装到临时目录。
   Linux 执行 `lc version` / `lcd -version` 与标签比对。
2. Android 只核对两个二进制的归档内容、`go version -m` 的
   `GOOS=android`、`GOARCH`、`CGO_ENABLED=1`，并以字符串核对嵌入的版本/提交；
   NDK 外部链接不保留 `-ldflags` 的常规 Go 构建信息。**不启动** Android 文件。
3. `v2.2.1` 起，Linux 行还会调用 `scripts/verify-release-deploy.sh`，由真实
   systemd 安装该标签的公开 Linux amd64 归档。脚本以 root 运行但只操作专用
   `lc-release-smoke` 服务、`/opt/lc-release-smoke/bin`、`/var/lib/lc-release-smoke`、
   `/etc/lc-release-smoke/lc.env` 和对应 systemd unit。
4. `v2.10.0` 起并行运行 `published-rootless`：在 Ubuntu 24.04 runner 上以普通
   用户从公网 Release 经 `deploy-rootless.sh` 下载并校验正式 Linux amd64
   归档，核对 rootless profile/版本/健康、TCP 与 UDP 8443 监听、未登录 401，
   并断言不存在 `/etc/lc`、`/var/lib/lc` 或 `/usr/local/bin/lc*`；再以 `lc-user
   uninstall` 检查一次性用户安装的清理。它不运行浏览器，也不接受 sudo。

真实运行范围仍是 Ubuntu amd64 runner 上的 Linux amd64；其余 Linux 架构与
Android 只编译、归档和静态校验。实际发布的证据在下一节，门槛存在不等于已通过。

## 3. 精确版本的 systemd 冒烟断言

该脚本固定 `LC_VERSION` 为触发流水线的标签，经仓库的 `scripts/deploy.sh`、再由
该脚本下载的 release 安装器与公开 `SHA256SUMS` 校验并安装。首次部署后断言：

- `systemctl is-active lc-release-smoke.service` 为 `active`；
- `lc version` 与 `lcd -version` 都包含精确的 `lc`/`lcd <标签>`；
- `ExecStart` 指向隔离目录中的 `lcd`，unit 只有
  `AmbientCapabilities=CAP_NET_BIND_SERVICE` 与相同 bounding 能力；
- 环境文件保留初次传入的 `LC_HOST=localhost`；
- 回环管理面的 `/api/health` 含 `"status":"ok"`，未登录 `/api/overview` 为 HTTP 401。

随后以不同的 `LC_HOST=must-not-overwrite.invalid` 触发第二次部署，再次检查版本、
服务与健康；同时比较 `panel.json`、`server.json`、`server.key`、`fullchain.pem`
和 `privkey.pem` 的 SHA-256 清单，必须与第一次完全相同。这验证的是升级不覆盖
面板状态、服务身份与证书，不是密码复杂度、证书信任或抗攻击测试。退出时无论
成功失败都停止并禁用该隔离服务、删除其文件和账户并重载 systemd；失败时打印
unit 日志和状态辅助诊断。

`v2.7.0` 起，同一脚本还在 `/tmp/lc-self-update-smoke.*` 的临时二进制目录中
实测公开自更新链路。它先用公开安装器安装 `v2.6.0` 的 `lc`/`lcd` 作为旧版种子，
再运行本次标签的新 `lc update -version <本次标签> -force -bin-dir <临时目录>`：
命令从真实 GitHub Releases API 取得当前标签的公开资产，核对同名 SHA-256，
在目标目录暂存并执行候选版本探针，然后替换两个旧二进制。断言两个版本均从
`v2.6.0` 变为本次精确标签，且目录内没有 `.lc-*` 暂存或回滚残留；稳定版还执行
`lc update -check`，输出应为当前版本与 latest 一致。这个场景的真实升级动作由
新 `lc` 对旧版种子文件执行，不是旧版 `v2.6.0` 自己升级，也不在 CI 中故意篡改
公网下载来触发真实回滚；摘要拒绝与替换失败回滚由远程 Test 中的可注入回环
测试覆盖。退出时临时目录与其余冒烟资源一并清除。

## 4. 已归档的公开运行

### v2.15.0

- `v2.15.0` 为独立 `lc fleet` 增加默认关闭的冷却到期恢复探测，产品实现提交为
  `c4f1a163daf5af534889b2dcfd99e4528f68a2cc`。该提交与随后记录已验证行为的
  文档提交 `74b79f1622c37e054bd649bfe28c398dbf7c8a78` 的 `main` 流水线均
  成功；实现与验收范围见
  [v2.15.0 发布说明](RELEASE_v2.15.0.md#验证范围)。
- 首次给 `74b79f1` 建标签时，[标签 Test 52647212200](https://github.com/LegspCpd/lc/actions/runs/52647212200)
  的竞态作业报告 `TestFleetServeActivelyRecoversCoolingNode` 失败，标签 Build
  成功但验收发布条件未满足。诊断日志显示测试的 10 毫秒冷却在负载较高的
  `-race` runner 上、轮询查看前已自然到期，原子调用计数仍为初始失败的 1；
  用例把 `Cooling=false` 误当作主动恢复发生，未出现数据竞态报告。该次试验
  标签已删除、没有创建 Release。测试修复提交
  `7517f2ea5d0bfef58b9fcd2c36ad182f023eb0dd` 不修改产品代码，等待成功探测
  计数达到 2 且错误/截止时间已清空后再断言。其
  [Test 52647873407](https://github.com/LegspCpd/lc/actions/runs/52647873407)
  3/3、[Build 52647873433](https://github.com/LegspCpd/lc/actions/runs/52647873433)
  18/18、[Acceptance 52648061111](https://github.com/LegspCpd/lc/actions/runs/52648061111)
  attempt 1 两档验收通过（默认 22.7 秒，rootless 28.9 秒）。
- 最终文档提交 `fc2dfd2c11b491177a53400258f521f83adb383d` 先在 `main` 完整
  验证：[Test 52648601990](https://github.com/LegspCpd/lc/actions/runs/52648601990)
  3/3、[Build 52648601920](https://github.com/LegspCpd/lc/actions/runs/52648601920)
  18/18、[Acceptance 52648793968](https://github.com/LegspCpd/lc/actions/runs/52648793968)
  attempt 1 的暂存、默认与 rootless 实际 Chromium 均成功（分别 23.2、24.7 秒）；
  `main` 的发布与公网安装作业按事件设计跳过。随后重新创建带说明标签：
  对象 `d1d02baf4140444ab94705c696130007cde9ccf4`， peeled commit 为
  `fc2dfd2…`；`git ls-remote` 核对远端 `refs/tags/v2.15.0` 及 peeled 引用一致。
- 正式标签 [Test 52649306276](https://github.com/LegspCpd/lc/actions/runs/52649306276)
  **3/3 成功**、[Build 52649306271](https://github.com/LegspCpd/lc/actions/runs/52649306271)
  **18/18 成功**、[Acceptance and Release 52649502732](https://github.com/LegspCpd/lc/actions/runs/52649502732)
  attempt 1 **6/6 成功**。暂存作业 `162931020767`；默认安装与 Chromium 作业
  `162931422018` 记录 `1 passed (23.3s)`；rootless 作业 `162931422039`
  记录 `1 passed (26.8s)`；发布作业 `162932035353` 校验全部 17 个归档后上传；
  公开归档 rootless 冒烟 `162932772938` 与 rootful 冒烟 `162932772944`
  均成功并完成卸载清理。这些耗时是浏览器功能场景用时，不是吞吐或精确速率。
- [v2.15.0](https://github.com/LegspCpd/lc/releases/tag/v2.15.0) 于
  `2026-12-30T00:55:25Z`（Asia/Shanghai 为 08:55:25）公开；GitHub API
  `releases/latest` 返回该版本，`draft=false`、`prerelease=false`。Release id
  `503245391`，36 个资产全部为 `uploaded` 且各自由 API 记录了 SHA-256：
  13 个 Linux 归档、4 个 Android 归档、17 个独立摘要、`SHA256SUMS` 和
  `install.sh`，合计 260302605 字节。匿名下载的 `SHA256SUMS` 为 1506 字节，
  SHA-256 `f33e47c88fe0c15487596a08823b2b9757154c02e3856eaa63b2d1276e380f25`；
  其 17 行逐项与 API 对应归档摘要一致。匿名下载的
  `lc-linux-amd64.tar.gz` 为 15990649 字节，SHA-256
  `11cfa677fd9f237e66c9d41cb3a20320463f124b6f3e285fa66ecb51ba2b8fe9`，
  与清单、API 和实算一致，实际校验输出 `OK`。`install.sh` 为 7862 字节，
  SHA-256 `55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`，
  与 API 一致；归档读取可见 21 个条目，含本次
  `docs/RELEASE_v2.15.0.md` 与带 v2.15.0 增量的 README。主机只下载、哈希并
  读取归档，没有执行归档中的程序。
- 公开安装冒烟实际记录：rootful 作业从公开归档执行首次安装、systemd 启动、
  回环鉴权边界、健康、幂等重部署，并以 v2.6.0 种子经公网自更新到 v2.15.0，
  最终报告 `Verified published v2.15.0: pinned binaries, first install, systemd
  startup, loopback auth boundary, health, idempotent redeploy and public-release
  self-update.`；rootless 作业以普通 runner 从公开归档下载校验、systemd --user
  启动、核对 profile/version 与鉴权边界后卸载，最终报告 `Verified published
  v2.15.0 without root: public download, checksum, rootless startup, profile/version
  health, auth boundary and cleanup.`。这证明归档安装、健康与自更新在本轮托管
  环境通过，不将恢复探测或安装健康检查外推为公网节点可用性、性能或抗审查实测。

### v2.14.0

- 代码提交 `0205ab635e6ba8dc74e5e48fa56e018fbfeae5cd` 在打标签前完成
  托管验证：[Test 52636516871](https://github.com/LegspCpd/lc/actions/runs/52636516871)
  3/3、[Build 52636516876](https://github.com/LegspCpd/lc/actions/runs/52636516876)
  18/18、[Acceptance and Release 52636751459](https://github.com/LegspCpd/lc/actions/runs/52636751459)
  attempt 2 的暂存、默认 systemd 安装和 rootless 两档真实 Chromium 通过。
  这是 `main` push 触发的验收，正式发布与公网安装作业按设计跳过。
- 该次验收没有一次通过，也没有改写失败记录。attempt 1 的 rootless 作业
  `162890893352` 成功，日志记录 `1 passed (28.7s)`；默认作业
  `162888688460` 的 systemd 反复报 `listen tcp :443: bind: address already
  in use`，`ss -ltnp` 显示端口由 GitHub runner 基础设施的
  `outbound-proxy` 绑定在 `127.0.0.2:443`，默认安装在服务可用性断言前失败，
  浏览器场景未执行。随后 `gh run rerun … --failed` 的 attempt 2 使用无冲突
  runner；默认作业 `162890891243` 在同一提交、同一验收脚本下完成不带端口
  覆盖的安装、认证边界与真实 Chromium 场景，日志记录 `1 passed (26.7s)`。
  这次重跑证明第二次执行通过，不证明默认 443 在任意共享主机上可用；项目
  没有终止运行器的代理，也没有放宽或伪造默认端口断言。两档日志均只归档
  功能验收结果，不是吞吐、线速精度或抗审查测量。
- 验证后的文档提交 `0faa7588eaa770fcb8dbc0ae9588101151f12433`
  又由 `main` push 完整验证：[Test 52638665847](https://github.com/LegspCpd/lc/actions/runs/52638665847)
  attempt 1 **3/3 成功**、[Build 52638666055](https://github.com/LegspCpd/lc/actions/runs/52638666055)
  attempt 1 **18/18 成功**、[Acceptance 52638855150](https://github.com/LegspCpd/lc/actions/runs/52638855150)
  attempt 1 的暂存、默认和 rootless 真实 Chromium 验收均成功，发布与公网安装
  作业仍按 `main` 事件设计跳过。打标签前最终提交三档全绿后，才用带说明标签
  对象 `bc46e0e599478114a0e10fd1caa91f180f959374` 指向该提交。远端引用核对
  确认标签对象、peeled commit 与 `refs/heads/main` 一致。
- 标签触发的 [Test 52639357062](https://github.com/LegspCpd/lc/actions/runs/52639357062)
  attempt 1 **3/3 成功**、[Build 52639357051](https://github.com/LegspCpd/lc/actions/runs/52639357051)
  attempt 1 **18/18 成功**、[Acceptance and Release 52639557078](https://github.com/LegspCpd/lc/actions/runs/52639557078)
  attempt 1 **6/6 成功**。标签验收的暂存作业 `162897665032`、默认安装与
  Chromium 作业 `162898423719`、rootless 安装与 Chromium 作业
  `162898423880`、发布作业 `162900003211`、公开归档两项冒烟作业
  `162900626702` 和 `162900626797` 均成功。两档标签内 Chromium 日志分别
  记录 `1 passed (22.9s)` 和 `1 passed (27.6s)`；这是功能验收用时，不是
  吞吐或精确速率基准。该次发布链一次通过，没有重跑。
- [v2.14.0](https://github.com/LegspCpd/lc/releases/tag/v2.14.0)
  于 `2026-12-29T23:51:33Z`（Asia/Shanghai 为 2026-12-30 07:51:33）公开。
  GitHub API 的 `releases/latest` 返回 `v2.14.0`，非 draft、非 prerelease；
  36 个资产全部为 `uploaded`：13 个 Linux 归档、4 个 Android 归档、17 个
  独立摘要、`SHA256SUMS` 和 `install.sh`。从公网匿名下载的 `SHA256SUMS`
  有 17 行，逐项与 GitHub API 为对应归档记录的 SHA-256 一致。实际匿名下载
  的 `lc-linux-amd64.tar.gz` 为 15972834 字节，哈希为
  `8ad023cd7c91a95acf38591b93e4626f2788756091b8b846005fc2db27d8335a`，
  对公布的摘要实际校验为 `OK`。`SHA256SUMS` 自身的 SHA-256 为
  `db1c8a04ce7903d2e038927590784cfb1e859d14635d64722c0b94f619e5445f`，
  与 GitHub API 和实际下载文件都一致。这些是本机对公开文件的下载与哈希
  核验，没有在主机上执行归档中的程序。
- 正式标签的 [公开安装冒烟日志](https://github.com/LegspCpd/lc/actions/runs/52639557078)
  记录了两档从公开 Release 实际下载安装。rootful 作业从公开归档安装并以
  root profile、v2.14.0 启动 systemd，核对鉴权边界、健康及重复部署，再以
  公开 Release 自更新同版并验证，最终日志为
  `Verified published v2.14.0: pinned binaries, first install, systemd startup,
  loopback auth boundary, health, idempotent redeploy and public-release
  self-update.`。rootless 作业以普通 runner 身份从公开归档下载安装，
  systemd --user 启动、profile/version 健康、鉴权边界与清理后记录
  `Verified published v2.14.0 without root: public download, checksum,
  rootless startup, profile/version health, auth boundary and cleanup.`。
  两条冒烟均结束并完成清理；不将安装健康检查外推为公网性能或抗审查实测。

### v2.13.1

- 带说明的标签对象为 `eb2a1c827776db4cfd1960b83d772430ba595121`，指向提交
  `fa70eefc4df7ed8d6c7023ebf1bcf389b513a6a1`。[v2.13.1](https://github.com/LegspCpd/lc/releases/tag/v2.13.1)
  于 `2026-12-29T22:27:23Z`（Asia/Shanghai 为 2026-12-30 06:27:23）公开。
  GitHub API 的 `releases/latest` 返回 `v2.13.1`，非 draft、非 prerelease；
  36 个资产全部为 `uploaded`：13 个 Linux 归档、4 个 Android 归档、17 个独立
  摘要、`SHA256SUMS` 和 `install.sh`。从公网匿名下载的 `SHA256SUMS` 有
  17 行，逐项与 GitHub API 为对应归档记录的 SHA-256 一致；实际匿名下载的
  `lc-linux-amd64.tar.gz` 经本地校验为 `OK`，哈希为
  `1e076f8db76a502498486af4b53e45b2adcd398b45b76fe86458be0b95b553c2`。
  `SHA256SUMS` 自身的 SHA-256 为
  `1002f97985184d1b558469975e139c66b8856edcd4e9d4a3396a2a45b4e976f4`，
  与 GitHub API 和实际下载文件都一致。这些是本机对公开文件的下载与哈希核验，
  没有在本机执行归档中的程序。
- 打标签前的两轮托管主分支验证均全绿。先验证代码提交
  `cfde96155b6af8e1810ad6330d56bd19a95664dc`：[Test 52625200207](https://github.com/LegspCpd/lc/actions/runs/52625200207)
  3/3、[Build 52625200314](https://github.com/LegspCpd/lc/actions/runs/52625200314)
  18/18、[Acceptance 52625411691](https://github.com/LegspCpd/lc/actions/runs/52625411691)
  的暂存和两档 Chromium 成功。再把说明与用法提交为 `fa70eef` 后重新完整
  验证：[Test 52626014819](https://github.com/LegspCpd/lc/actions/runs/52626014819)
  3/3、[Build 52626014734](https://github.com/LegspCpd/lc/actions/runs/52626014734)
  18/18、[Acceptance 52626202281](https://github.com/LegspCpd/lc/actions/runs/52626202281)
  的暂存、默认 systemd 与 rootless 真实 Chromium 成功。两轮均未提前发布；
  等 `fa70eef` 的上述结果完整后再创建标签。
- 正式标签的 [Test 52626746324](https://github.com/LegspCpd/lc/actions/runs/52626746324)
  3/3、[Build 52626746331](https://github.com/LegspCpd/lc/actions/runs/52626746331)
  18/18 成功。[Acceptance and Release 52626939850](https://github.com/LegspCpd/lc/actions/runs/52626939850)
  在 attempt 1 即 **6/6 成功**：暂存、默认和 rootless 两档浏览器、正式发布、
  默认档和 rootless 档的公网安装冒烟全部通过，没有重跑或跳过失败作业。默认
  Chromium 日志报告 `1 passed (23.3s)`，rootless 报告 `1 passed (21.2s)`；
  它们执行与 `v2.13.0` 相同的 QUIC 包信封和既有数据面/控制面回归，不因本次
  仅改自更新元数据而省略真实安装。
- 发布后默认档的冒烟日志先记录公开安装归档校验 `lc-linux-amd64.tar.gz: OK`、
  健康返回 `{"product":"lc","profile":"root","status":"ok","version":"v2.13.1"}`，
  再次核对归档、重复部署与认证边界后，以旧版种子检验新二进制自更新：
  `lc is up to date (v2.13.1; checked v2.13.1)`，随后输出
  `updated lc and lcd to v2.13.1; restart any running lcd service to use the new binaries`，
  最终报告 `Verified published v2.13.1: pinned binaries, first install, systemd
  startup, loopback auth boundary, health, idempotent redeploy and
  public-release self-update.`。与 `v2.13.0` 两次在元数据查询处 HTTP 403 失败
  不同，这次真实公开自更新在作业首次尝试就成功。该作业经
  `sudo --preserve-env=LC_VERSION,GH_TOKEN` 启动验收脚本；补丁后的二进制优先
  选用该认证令牌进行元数据查询。日志没有记录 GitHub 内部如何记账，因此不
  推断具体剩余配额数值，也不把本次成功当作匿名额度保证。
- rootless 公开冒烟全程拒绝 `sudo`，归档校验 `OK`，输出
  `lc rootless: active (systemd --user lc.service, pid 2195)`，随后报告
  `Verified published v2.13.1 without root: public download, checksum, rootless
  startup, profile/version health, auth boundary and cleanup.`。两类安装均完成
  卸载及清理。新增令牌测试属于本地 HTTP 回环验证，真实验收证明的是本次
  GitHub 托管环境的请求可成功，不保证其他网络、账户权限或未来配额策略。
- 证据边界：真实运行仍仅在 Ubuntu 24.04 amd64 runner；其余 Linux 目标及
  Android 四 ABI 只编译、归档和静态校验。本补丁未改变传输、配置、身份认证、
  摘要校验或回滚协议，不实现 [LC_VNEXT.md](LC_VNEXT.md) 中仍待完成的大项；
  QUIC 包信封仍是默认关闭、未获第三方审计的实验能力，没有新增吞吐、抗审查
  或原生 Hysteria/sing-box 互操作结论。

### v2.13.0（发布后冒烟发现匿名 API 403；由 v2.13.1 补丁修复）

- 带说明的标签对象为 `9eab390490016b4dcab328255d524ea25a0ccb8d`，指向提交
  `f87238ad6ad77e8f1e43a2f83f0d9700269d0dc2`。[v2.13.0](https://github.com/LegspCpd/lc/releases/tag/v2.13.0)
  于 `2026-12-29T22:04:50Z`（Asia/Shanghai 为 2026-12-30 06:04:50）公开，非
  draft、非 prerelease；36 个资产均为 `uploaded`。它先在成功的主分支验收后
  打标签，不能把“资产已发布”写成“整条标签验收全绿”。
- 该提交在主分支的 [Test 52622328314](https://github.com/LegspCpd/lc/actions/runs/52622328314)
  3/3、[Build 52622328285](https://github.com/LegspCpd/lc/actions/runs/52622328285)
  18/18、[Acceptance 52622525052](https://github.com/LegspCpd/lc/actions/runs/52622525052)
  的暂存、默认安装与 rootless 两档真实 Chromium 都成功；三个发布相关作业因
  push `main` 按设计跳过。
- 标签的 [Test 52623011599](https://github.com/LegspCpd/lc/actions/runs/52623011599)
  3/3、[Build 52623011579](https://github.com/LegspCpd/lc/actions/runs/52623011579)
  18/18 成功。[Acceptance and Release 52623224791](https://github.com/LegspCpd/lc/actions/runs/52623224791)
  **最终结论为 failure**：attempt 1 与仅重跑失败作业后的 attempt 2 中，暂存、
  默认与 rootless 浏览器、发布和 rootless 公开下载冒烟均成功，唯有默认档位的
  `Download published Linux release and smoke-test install` 两次失败。两档浏览器
  都覆盖了实验 QUIC 包信封控件、保存刷新、关闭/更换密钥语义及既有回环回归；
  本次标签的失败不在浏览器阶段，也没有出现摘要不符或替换回滚。
- 公开 `v2.13.0` 安装、systemd 健康、幂等重部署和清理已完成，随后新安装的
  `v2.13.0` 执行自更新复验时报
  `lc: error: query release metadata: HTTP 403`。失败点在读取公开 Release 元数据，
  尚未进入资产摘要校验或二进制替换。`v2.13.0` 的更新器只发出匿名元数据请求，
  不会使用环境中已有的 `GH_TOKEN`；共享 runner 出口的匿名 GitHub API 可能限流
  或拒绝访问，因此不能把该现象写成下载文件被篡改，也不能把已有令牌当成旧版
  已经支持的功能。原始失败可在该运行 attempt 1 与 attempt 2 的默认档位作业
  日志中复核。
- `v2.13.0` 是已公开且不可变的历史版本，撤回或覆盖标签会破坏可追溯性，所以
  保留该版本及其真实失败记录。[v2.13.1](RELEASE_v2.13.1.md) 是同一 QUIC 包信封
  能力的自更新可用性补丁：默认官方元数据请求可选择使用调用者提供的环境令牌，
  并且不把令牌发往归档/摘要下载。它随后走独立标签的完整测试、正式发布、
  公开下载摘要核验及两档冒烟，结果见本页上方的 `v2.13.1` 记录；该补丁不改写
  `v2.13.0` 的历史结论。
- 证据边界：该标签的真实运行仍只在 Ubuntu 24.04 amd64 runner；其余 Linux 目标
  与 Android 四 ABI 只编译、归档与静态校验。包信封是默认关闭的实验层，非
  Hysteria2/sing-box 原生实现，没有独立安全审计、性能或抗审查保证；不表示
  [LC_VNEXT.md](LC_VNEXT.md) 中其他未实现能力已经交付。

### v2.12.0

- 带说明的标签对象为 `334a31cf311e5e6adfa6c21d1d69375190d596aa`，指向提交
  `a500281e268caacbcab26d2de2b0d2eed52845ff`。
  [v2.11.0](https://github.com/LegspCpd/lc/releases/tag/v2.11.0) 之后的公开
  [v2.12.0](https://github.com/LegspCpd/lc/releases/tag/v2.12.0) 于
  `2026-12-29T21:15:37Z`（Asia/Shanghai 为 2026-12-30 05:15:37）发布。
  GitHub API 的 `releases/latest` 核验其为仓库 `latest`，非 draft、非
  prerelease；36 个资产全部为 `uploaded`：13 个 Linux 归档、4 个 Android
  归档、17 个独立摘要、`SHA256SUMS` 和安装器源码 `install.sh`。从公网下载的
  `SHA256SUMS` 有 17 行，逐项与 GitHub 为对应归档记录的 SHA-256 摘要一致，
  汇总文件自身的 SHA-256 也与其 API 摘要一致；没有在本机运行归档。
- 正式标签的 [Test 52614195126](https://github.com/LegspCpd/lc/actions/runs/52614195126)
  3/3 成功，覆盖 Dashboard 类型检查与 Vite 构建、Linux amd64 单元/回环集成与
  vet、竞态检测及格式/脚本校验；[Build 52614195228](https://github.com/LegspCpd/lc/actions/runs/52614195228)
  18/18 成功，即 Web 构建、13 个 Linux 目标和 4 个 Android ABI。
- [Acceptance and Release 52614405302](https://github.com/LegspCpd/lc/actions/runs/52614405302)
  attempt 1 的暂存与 rootless 浏览器成功，但默认档位在进入浏览器前健康检查
  失败。`lcd` 报 `listen tcp :443: bind: address already in use`，是托管
  runner 的既有监听与默认特权端口冲突，不是配额或页面断言失败。保留该次
  失败记录后仅重跑失败作业；attempt 2 的默认档位在新 runner 上通过，真实
  Chromium 报告 `1 passed (20.0s)`，同标签 rootless attempt 1 报告
  `1 passed (21.5s)`。
- 两档均由新下载的安装归档启动真实 `lc`，覆盖原有身份、访问策略与流量计量
  回归，并新增有效载荷配额场景：非法额度输入不提交；设置 `0.0001 GiB` 后
  刷新仍显示持久化的额度；耗尽后拒绝准入、显示 100% 并撤销在途会话；降低
  额度到当前用量以下及提高后的显示与准入语义；离线 `reset-traffic` 清零配额
  用量但保留传输遥测；轮换后新身份从新遥测计数出发。最终用新 bundle 启动的
  `lc` 经真实 gRPC 回环 TCP 传输 32 KiB，对账服务端实际交付的上下行有效
  载荷、配额用量与额度扣除。浏览器显示按 `Intl.NumberFormat` 舍入，例如
  `41800` 字节余量显示为 `40.8 KB remaining`；额度执行仍使用整数字节。
- attempt 2 随后达到最终整体成功：`Publish tagged release assets` 从已验收的
  暂存集发布资产；`Download published Linux release and smoke-test install`
  从最终公开 Release 下载并核对 `lc-linux-amd64.tar.gz: OK`，报告
  `{"product":"lc","profile":"root","status":"ok","version":"v2.12.0"}`，
  完成首次 systemd 安装、认证边界、健康、幂等重部署与公开自更新复验，最终
  输出 `Verified published v2.12.0: pinned binaries, first install, systemd
  startup, loopback auth boundary, health, idempotent redeploy and
  public-release self-update.`；`Download published Linux release and
  smoke-test rootless install` 全程拒绝 sudo，报告
  `lc rootless: active (systemd --user lc.service, pid 2208)`，并输出
  `Verified published v2.12.0 without root: public download, checksum,
  rootless startup, profile/version health, auth boundary and cleanup.`。
  两类安装随后均完成卸载与清理。
- 证据边界与 `v2.11.0` 相同：真实运行只在 Ubuntu 24.04 amd64 runner；其余
  Linux 目标与 Android 四 ABI 只编译、归档与静态校验，没有 Android 真机运行。
  配额是持久化软预算，已在途块可令实际用量略超额度；不提供商计划中的硬实时
  封顶、精确计费、跨实例协调或 WAL。没有真机 TUN、原生 LC-UDP/Brutal、
  REALITY、后量子全套、公网抗封锁或吞吐结论。本版发布不表示
  [LC_VNEXT.md](LC_VNEXT.md) 中未实现的大项已经完成。

### v2.11.0

- 带说明的标签对象为 `49e883854bbf99fe40deda4a541871bee063628a`，指向提交
  `f8ad5dc99aa7f969857a7dc3d35ff8ff7c2cf368`。
  [v2.10.0](https://github.com/LegspCpd/lc/releases/tag/v2.10.0) 之后的公开
  [v2.11.0](https://github.com/LegspCpd/lc/releases/tag/v2.11.0) 于
  `2026-12-29T19:58:21Z`（Asia/Shanghai 为 2026-12-30 03:58:21）发布。
  GitHub API 的 `releases/latest` 核验其仓库 `latest`，非 draft、非 prerelease；
  36 个资产全部为 `uploaded`：17 个平台归档、17 个独立摘要、`SHA256SUMS`
  和安装器源码 `install.sh`。从公网下载的 `SHA256SUMS` 有 17 行，逐项与
  GitHub 为该归档记录的 SHA-256 一致；没有在本机运行归档。
- 正式标签的 [Test 52600659991](https://github.com/LegspCpd/lc/actions/runs/52600659991)
  3/3 成功，覆盖 Dashboard 类型检查与 Vite 构建、Linux amd64 单元/回环集成与
  vet、竞态检测及格式/脚本校验；[Build 52600660071](https://github.com/LegspCpd/lc/actions/runs/52600660071)
  18/18 成功，即 Web 构建、13 个 Linux 目标和 4 个 Android ABI。
- [Acceptance and Release 52601046272](https://github.com/LegspCpd/lc/actions/runs/52601046272)
  attempt 1 的暂存与 rootless 浏览器成功，但默认档位在进入浏览器前健康检查
  失败。诊断 `ss -ltnp` 显示 runner 上的 `outbound-proxy` 已监听
  `127.0.0.2:443`，`lcd` 报 `listen tcp :443: bind: address already in use`。
  这是托管 runner 的既有监听与默认特权端口冲突，不是流量对账断言失败。
  保留首轮失败记录后仅重跑失败作业；attempt 2 的默认档位在新 runner 上通过，
  真实 Chromium 报告 `1 passed (17.2s)`，同标签 rootless 档位报告
  `1 passed (16.2s)`。两档都验证安装归档中的真实 `lc` 经 gRPC 对回环 TCP
  回声传输 32 KiB，客户端关闭后归档计量，核对 API 载荷/记录/开销、非零开销，
  以及从客户端页切回概览并刷新后总账、传输卡片与客户端行的真实显示。
- attempt 2 随后达到最终整体成功：`Publish tagged release assets` 从已验收的
  暂存集发布资产；`Download published Linux release and smoke-test install`
  从最终公开 Release 下载并核对 `lc-linux-amd64.tar.gz: OK`，报告
  `{"product":"lc","profile":"root","status":"ok","version":"v2.11.0"}`，
  完成首次 systemd 安装、认证边界、健康、幂等重部署与公开自更新复验，最终
  输出 `Verified published v2.11.0: pinned binaries, first install, systemd
  startup, loopback auth boundary, health, idempotent redeploy and
  public-release self-update.`；`Download published Linux release and
  smoke-test rootless install` 全程拒绝 sudo，报告
  `lc rootless: active (systemd --user lc.service, pid 2202)`，并输出
  `Verified published v2.11.0 without root: public download, checksum,
  rootless startup, profile/version health, auth boundary and cleanup.`。
  两类安装随后均完成卸载与清理。
- 证据边界与 `v2.10.0` 相同：真实运行只在 Ubuntu 24.04 amd64 runner；其余
  Linux 目标与 Android 四 ABI 只编译、归档与静态校验。没有真机 TUN、原生
  LC-UDP/Brutal、REALITY、后量子全套、公网抗封锁或吞吐结论。本版发布不表示
  [LC_VNEXT.md](LC_VNEXT.md) 中未实现的大项已经完成。

### v2.10.0

- 带说明的标签对象为 `6c5fd23828b2ada2cc7ca94fe6e1e25bf83e55e7`，指向提交
  `049a5a5b4230a4ada16fa2147a153d6d1f58a4d0`。
- [v2.9.0](https://github.com/LegspCpd/lc/releases/tag/v2.9.0) 之后的公开
  [v2.10.0](https://github.com/LegspCpd/lc/releases/tag/v2.10.0) 于
  `2026-12-29T05:10:00Z`（Asia/Shanghai 为 2026-12-29 13:10:00）发布。
  最终由 GitHub API 的 `releases/latest` 核验为仓库 `latest`，非 draft、
  非 prerelease，36 个资产全部为 `uploaded`：17 个平台归档、17 个独立摘要、
  `SHA256SUMS` 和安装器源码 `install.sh`。从公网下载的 `SHA256SUMS` 有
  17 行，逐项与 GitHub 为该归档记录的 SHA-256 一致；没有在本机运行归档。
- 正式标签的[Test 52454681914](https://github.com/LegspCpd/lc/actions/runs/52454681914)
  3/3 成功，覆盖 Dashboard 类型检查与 Vite 构建、Linux amd64 单元/回环集成与
  vet、竞态检查及格式/脚本校验；[Build 52454681933](https://github.com/LegspCpd/lc/actions/runs/52454681933)
  18/18 成功，即 Web 构建和 13 个 Linux + 4 个 Android 目标。
- [Acceptance and Release 52454851256](https://github.com/LegspCpd/lc/actions/runs/52454851256)
  最终整体成功：暂存、两个真实浏览器作业、发布和两个公开产物作业均为成功。
  默认档位在一次性 Ubuntu runner 上安装后由 `published-install` 从最终公开
  Release 重新下载，报告 `lc-linux-amd64.tar.gz: OK`，复验两次 systemd 安装、
  健康、认证边界、幂等重部署与公开自更新。rootless 作业以普通 runner 用户安装
  `v2.10.0`，确认 TCP 与 UDP 8443 监听、未登录概览 401、用户单元 active、
  PID 属普通用户和 `LC_PROFILE=rootless`；真实 Chromium 报告 `1 passed (11.4s)`，
  随后 `lc-user uninstall` 确认二进制、环境、unit、数据、状态与日志清理。
  `published-rootless` 全程拒绝 sudo，从最终公开 Release 下载并核对
  `lc-linux-amd64.tar.gz: OK`，报告 `lc rootless: active (systemd --user
  lc.service, pid 2199)`，完成健康、认证、监听与卸载清理复验。
- 标签公开后对带说明标签的远端引用做了一次规范化更新，触发最终流水线。
  其首轮验收中默认档位安装已写出单元，但服务在 `listen tcp :443: bind:
  address already in use` 处退出，健康检查失败，尚未进入浏览器；同轮暂存与
  rootless 浏览器作业成功。对失败作业执行 `gh run rerun --failed` 后，
  attempt 2 的默认安装／真实 Chromium 通过（`1 passed (12.5s)`，健康响应为
  `status=ok`、`profile=root`、版本 `v2.10.0`），发布作业重新校验并从最终
  构建上传资产，两个公开产物作业随后通过。保留这一记录说明特权 `:443` 的
  真实验收可能受 runner 端口占用影响；没有把失败的首轮写成成功，也没有在
  本机重跑或放宽默认端口断言。
- 证据边界：真实运行仍只在 Ubuntu 24.04 amd64 runner 上；其余 Linux 目标及
  Android 四 ABI 只编译、归档和静态校验。本次 rootless 实跑走
  `systemd --user` 分支，没有在无用户 D-Bus 的真实主机上实测自动降级到后台
  进程的分支；后者不承诺自动拉起或开机自启。浏览器证据只覆盖所测 Chromium
  的管理场景，不代替其他浏览器、移动布局、同 UID 恶意进程隔离、匿名性、
  公网吞吐或抗封锁保证。

### v2.9.0

- 带说明的标签对象为 `c9a4b9998204068f69c66c0dfca4ae5981e5b91d`，指向提交
  `23e48ab7622567032ecf1a0be962f4904088ea57`。
- [v2.8.0](https://github.com/LegspCpd/lc/releases/tag/v2.8.0) 之后的公开
  [v2.9.0](https://github.com/LegspCpd/lc/releases/tag/v2.9.0) 于
  `2026-12-28T21:24:45Z`（Asia/Shanghai 为 2026-12-29 05:24:45）发布。
  GitHub API 核验它是仓库 `latest`，非 draft、非 prerelease，36 个资产全部为
  `uploaded`：13 个 Linux 与 4 个 Android 归档、17 个独立摘要、`SHA256SUMS`
  和安装器源码 `install.sh`。公开下载的 `SHA256SUMS` 有 17 行，逐项与
  GitHub 为该归档记录的 SHA-256 一致。
- 标签流水线：[Test 52387996412](https://github.com/LegspCpd/lc/actions/runs/52387996412)
  3/3 成功，覆盖 Dashboard 类型检查与 Vite 构建、Linux amd64 单元/回环集成与
  vet、竞态检查及格式/脚本校验；[Build 52387996674](https://github.com/LegspCpd/lc/actions/runs/52387996674)
  18/18 成功，即 Web 构建和 13 个 Linux + 4 个 Android 目标。
- [Acceptance and Release 52388201684](https://github.com/LegspCpd/lc/actions/runs/52388201684)
  4/4 成功：从该次 Build 暂存的产物打包，真实 Chromium 对默认 systemd 安装的
  管理面验收通过后，才发布公开资产，最后由 `published-install` 从公开 Release
  重新下载并完成 Linux amd64 冒烟。
- 真实浏览器日志先记录安装 `v2.9.0`、归档校验 `lc-linux-amd64.tar.gz: OK`，
  `lcd` / `lc` 的版本提交均为 `23e48ab7622567032ecf1a0be962f4904088ea57`；
  随后 Playwright 单场景报告 `1 passed (13.2s)`。同一场景覆盖面板登录、
  安全响应头、客户端配置导出、传输选择保存与刷新、生命周期通知表单边界。
- 发布后冒烟日志记录公开 Linux amd64 归档两次 systemd 安装，健康响应
  `{"product":"lc","status":"ok","version":"v2.9.0"}`，检查更新得到
  `lc is up to date (v2.9.0; checked v2.9.0)`；随后从公开的旧版种子自更新到
  本次发布，得到 `updated lc and lcd to v2.9.0`，最终报告
  `Verified published v2.9.0: pinned binaries, first install, systemd startup,
  loopback auth boundary, health, idempotent redeploy and public-release self-update.`
- 首次标签尝试 `b8d49c1` 的 Test 与 Build 成功，但验收运行 `52386097134`
  的默认安装／浏览器作业在健康检查处失败，发布作业被跳过，没有生成不完整的
  Release。修复提交 `23e48ab` 让每个本地 HTTP 服务把 `http.ErrServerClosed`
  归一为正常退出，以 `sync.WaitGroup` 等待所有服务，并在关闭错误通道后读取
  剩余结果，避免首个致命错误已被 `select` 取走时固定次数排空永久阻塞。
  未修复的标签已撤回并重新指向该修复提交；其 `main` 上 Test `52387276207`
  3/3、Build `52387276115` 18/18、验收 `52387470933` 的暂存与浏览器作业均成功。
- 证据边界：QUIC 载体由 Test 中的真实 UDP/QUIC 回环集成测试验证握手、认证、
  流控与传输计数；没有用原生 Hysteria2/Salamander 客户端互操作，也没有测得
  公网吞吐、延迟、抗丢包或抗封锁结论。真实安装运行仍仅 Linux amd64；其余
  Linux 目标及 Android 四 ABI 仍只编译和静态校验，不启动 Android 二进制。

### v2.8.0

- 带说明的标签对象为 `2acdc5a300931653ca73a16dd67e6210e6914a93`，指向提交
  `5d8f1f3d30c78490b5d33e2985760f27d2707e7a`。
- [v2.8.0](https://github.com/LegspCpd/lc/releases/tag/v2.8.0) 是公开、非 draft、
  非 prerelease 的 Release，仓库 `latest` 指向它。GitHub API 核验共有 36 个
  `uploaded` 资产：17 个平台归档、17 个独立摘要、`SHA256SUMS` 和 `install.sh`。
- 标签流水线：[Test 52378468721](https://github.com/LegspCpd/lc/actions/runs/52378468721)
  3/3 个作业成功，包含 Dashboard 类型检查与 Vite 构建、Linux amd64 单元/回环
  集成与 vet、竞态检查及格式/脚本校验；[Build 52378468821](https://github.com/LegspCpd/lc/actions/runs/52378468821)
  18/18 个作业成功，即 Web 构建和 13 个 Linux + 4 个 Android 目标。
- [Acceptance and Release 52378714929](https://github.com/LegspCpd/lc/actions/runs/52378714929)
  是标签构建完成后的验收运行，`stage`、`browser-e2e`、`publish`、
  `published-install` 4/4 成功。发布阶段在 `2026-12-28T20:28:07Z`
  （Asia/Shanghai 为 2026-12-29 04:28:07）创建公开 Release；随后
  `published-install` 才从公开资产重新下载并完成安装冒烟。
- 真实 Chromium 日志记录 `tests/panel.spec.js:33:1` 的单场景
  `1 passed (11.7s)`，其中已包含上述新增通知表单的保存、刷新、停用与移除断言。
  该场景只操作本地面板及示例 HTTPS 地址，不验证真实第三方接收端。
- 发布后冒烟日志显示以公开 `v2.8.0` Linux amd64 归档完成两次 systemd 安装，
  版本为 `lc v2.8.0` / `lcd v2.8.0 (commit 5d8f1f3…, built 2026-12-28T20:24:52Z)`；
  随后用公开 `v2.6.0` 种子在临时目录执行自更新，输出
  `updated lc and lcd to v2.8.0`，并最终报告
  `Verified published v2.8.0: pinned binaries, first install, systemd startup,
  loopback auth boundary, health, idempotent redeploy and public-release self-update.`。
- 同提交的 `main` 预验收也已成功：Test `52377608222` 为 3/3、Build
  `52377608289` 为 18/18，未打标签的 Acceptance `52377852767` 的临时安装与
  浏览器作业通过，发布相关作业按设计跳过。
- 证据边界：通知单元/回环集成测试使用本地 TLS `httptest` 服务器验证投递、
  重试、脱敏、拒绝重定向和队列状态；未用真实第三方 Webhook 或公网 DNS
  验证端到端可达性。Linux 运行执行仍只在 Ubuntu amd64 runner，Android 及
  其余 Linux 目标仍只编译和静态校验；没有新增性能倍数或抗审查保证。

### v2.2.1

- 标签为带说明的标签对象 `55828ddab6db85c824f65e1c6f5d0478c23c5e02`，指向提交
  `20d27264edfe45b8b9e764cf3065ecb5a2a60b51`。
- Release：<https://github.com/LegspCpd/lc/releases/tag/v2.2.1>，2026-12-28
  `17:36:38Z`（2026-12-29 01:36:38，Asia/Shanghai）公开，非 draft、非 prerelease，
  当时仓库的 `latest` 指向它。17 个平台归档、17 个独立摘要与一个汇总摘要均已上传。
- 工作流运行：[CI run 52348788536](https://github.com/LegspCpd/lc/actions/runs/52348788536)，
  事件 `push` 标签，结论 `success`，**24/24 个作业成功**。Android 四 ABI 仍只编译/
  静态检验，运行执行仍仅发生在 GitHub 的 Linux amd64 runner。
- 精确版本部署证据：作业 `Published install smoke (linux/amd64)` 的日志显示
  `Installing lc v2.2.1 into /opt/lc-release-smoke/bin...`，实际启动专用 systemd
  unit 并以 `LC_HOST=must-not-overwrite.invalid` 再次部署；两次打印的版本均为
  `lc v2.2.1 (20d27264edfe45b8b9e764cf3065ecb5a2a60b51, ...)` 与对应的 `lcd v2.2.1`，
  最终脚本输出 `Verified published v2.2.1: pinned binaries, first install, systemd
  startup, loopback auth boundary, health and idempotent redeploy.`。这是发布后的
  public release 资产经过真实 systemd 的首次安装与幂等重部署，而非仅运行版本命令。
- 限制仍是第 5 节所述：Android 未真机执行，非 amd64 Linux 目标仅交叉编译，
  没有外网/第三方抗审查或性能测量；文档调研本身不改变线协议。

### v2.2.0

- 标签提交：`f237236d739fe2a28b9ec8cb7e02efd0a5858dbc`。
- Release：<https://github.com/LegspCpd/lc/releases/tag/v2.2.0>，2026-12-28
  `17:21:04Z`（2026-12-29 01:21:04，Asia/Shanghai）公开，非 draft、非 prerelease，
  35 个资产。
- 工作流运行：[CI run 52345995867](https://github.com/LegspCpd/lc/actions/runs/52345995867)，
  事件 `push` 标签，结论 `success`，**24/24 个作业成功**。构成为：1 个 Web 构建、
  1 个原生测试、1 个竞态/格式/脚本检查、1 个 systemd 部署冒烟、17 个编译矩阵、
  1 个打包发布、2 个发布后安装验证（Linux amd64 实机执行版本命令；Android
  amd64 仅静态检验）。
- 解释：这次运行的 `deploy-smoke` 在发布之前使用 `latest`，发布后 Linux 安装
  验证只执行了版本命令；因此 `v2.2.0` 资产本身没有在该次运行中做精确标签的
  systemd 部署。`v2.2.1` 新增的发布后固定标签步骤补上了这条证据。

## 5. 能说与不能说

可以说：通过自动化的 Linux amd64 原生测试/竞态检查、17 目标编译打包、公开归档
摘要校验与版本可见性检查；部署脚本在 Ubuntu runner 的真实 systemd 上通过首次
安装、回环管理面边界与幂等重部署。不能据此推断其他发行版/CInit、容器、云镜像、
真实公网入口或所有 Android 设备已经真机运行通过，也不能推断协议抗封锁或性能。
这些结论属于未来在相应环境取得的证据，不能由本次绿色流水线代替。
