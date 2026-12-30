# lc v2.19.0：可选的 HTTPS 管理面板入口

`v2.19.0` 为 `lcd` 增加**默认关闭、显式启用**的 HTTPS 管理监听。它是优先级 4
中“可选远程 HTTPS”的基础增量，不是新的 LC-1 载体、通用代理内核或第三方面板
兼容层。原有回环明文管理面、默认安装、LC-1 线协议、客户端 bundle、传输整形、
准入策略与 rootless/root-assisted 档位均不改；升级本身不打开任何新端口。

## 主要变化

- `lcd` 新增 `-panel-tls-listen`（`LC_PANEL_TLS_LISTEN`）。空值关闭；非空时在
  同一进程另起一个 HTTPS 监听，复用管理路由、HTML、API、CSRF 头和身份状态。
  最低 TLS 1.3，ALPN 为 HTTP/2 或 HTTP/1.1。原明文端口继续运行，没有关闭它的
  新开关，也没有自动从 HTTP 跳到 HTTPS。
- 证书缺省复用中继的 TLS 证书与私钥；可用 `-panel-tls-cert` /
  `-panel-tls-key`（或 `LC_PANEL_TLS_CERT` / `LC_PANEL_TLS_KEY`）成对指定独立
  PEM 证书链/私钥。HTTPS 监听为空时提供证书项、仅给证书或密钥之一、无法读取
  或配对、或监听绑定失败时，启动失败，不静默降级到明文。
- HTTPS 响应发送 `Strict-Transport-Security: max-age=31536000`；明文响应不含
  HSTS。直接经 TLS 登录所发的会话 Cookie 带 `Secure`，同时保留 `HttpOnly`、
  `SameSite=Strict` 以及既有 CSRF 防护。它不改变已经通过明文发送的凭据。
- rootless 档的 HTTPS 监听端口也强制在 `1024..65535`。`deploy.sh` 与
  `deploy-rootless.sh` 仅在新建 `lc.env` 时写入三个空默认项，不覆盖已有环境
  文件；它们不会自动签发证书、放行防火墙或开启 TLS 监听。

配置例子、同时运行两个面的暴露边界及完整限制见
[PANEL_HTTPS.md](PANEL_HTTPS.md)。这不是自动 ACME/Let's Encrypt、证书热重载、
证书上传界面、mTLS、多管理员/RBAC、HTTP 自动跳转、HTTP/3 管理入口或抗封锁
证明；默认自签证书适合受控环境，直接公网暴露需自备可信证书、私钥保护、网络
访问控制与更新运维。

## 验证范围

功能代码提交为 `ec5e11f1737081d8f6e9cca375c7514481e331ee`
（`feat(lcd): add opt-in HTTPS dashboard listener`）。它修改
`internal/panel/app.go`、`internal/panel/bootstrap.go`、`cmd/lcd/main.go`、
两个部署脚本，并新增 `internal/panel/https_test.go` 与
`e2e/tests/https-panel.spec.js`。以下流水线均在 GitHub Actions 的真实 Linux
runner 上执行，开发机只做格式化、语法检查、静态检查和文档编辑，没有在本机
编译或运行 Go 二进制。

- **Test** [52671203731](https://github.com/LegspCpd/lc/actions/runs/52671203731)
  **3/3 成功**。`Dashboard (typecheck + Vite)` 作业 `163002688529`；
  `Test (Linux amd64)` 作业 `163002823439`；`Race, formatting, shell and
  browser-test syntax` 作业 `163002823479`。新 Go 回环测试实际检查：默认关闭；
  缺省复用同一中继证书；独立证书的 TLS 1.3/HTTP2、HSTS、`Secure` 管理会话和
  受保护概览访问；错误证书配置拒绝启动。Playwright 规格文件通过语法检查，
  真实验收在下面的工作流完成。
- **Build**
  [52671203698](https://github.com/LegspCpd/lc/actions/runs/52671203698)
  **18/18 成功**：仪表盘构建 1 项、Linux 交叉编译 13 项、Android 四 ABI 编译
  4 项。它证明构建成功，不把 Android 产物冒充为已在设备上运行。
- **Acceptance and Release**
  [52671375521](https://github.com/LegspCpd/lc/actions/runs/52671375521)
  `main` 运行成功：`Verify tests and stage artifacts` 作业 `163003262217`；
  默认安装的真实 Chromium 作业 `163003748732` **2 passed (24.2s)**；rootless
  普通用户安装的真实 Chromium 作业 `163003748717` **2 passed (24.7s)**。
  每个作业的第一个场景是既有的完整安装/数据面浏览器流程，第二个是新增的
  `optional HTTPS dashboard: real Chromium setup over TLS with Secure session
  and plaintext loopback unchanged`：从实际安装的二进制启动临时独立 `lcd`，
  在真实 Chromium 经 TLS 完成首次管理员设置、刷新与运行条验证，同时核对明文
  健康接口不受影响。测试显式接受临时自签证书，因此不证明公共 CA 信任链。该
  `main` 运行的发布与下载公开安装三个作业按事件条件正常跳过，没有冒充已发布。

这些结果证明所测 Linux runner/Chromium 与回环条件中的功能路径，不是第三方
安全审计、所有浏览器/发行版矩阵、真实公网服务等级、证书供应商集成或抗审查
测试。全量清单中未实现项见 [LC_VNEXT.md](LC_VNEXT.md)。

## 正式标签与公开产物

技术文档与首轮验证记录提交为
`33540239477c872ffd91866eaccc71d0af2af755`（`docs(lc): document opt-in HTTPS
dashboard and verification`）。它先在 `main` 上通过：Test
[52672546620](https://github.com/LegspCpd/lc/actions/runs/52672546620) 3/3、
Build [52672546595](https://github.com/LegspCpd/lc/actions/runs/52672546595)
18/18、Acceptance and Release
[52672713196](https://github.com/LegspCpd/lc/actions/runs/52672713196) 的暂存
与两档真实 Chromium 均成功，三个仅标签发布/公开安装作业按事件跳过。

随后在该提交上创建带说明的 `v2.19.0` 标签：标签对象
`aed242a8cbf83356f0f5df155f78b1c39ea373cf`，peeled commit
`3354023…`；推送后正式流水线实际结果：

- **Test**
  [52673185478](https://github.com/LegspCpd/lc/actions/runs/52673185478)
  **3/3 成功**。作业 `163009140930`（Dashboard typecheck/构建）、
  `163009426982`（Linux amd64 测试）、`163009427066`（竞态、格式、shell 及
  浏览器测试语法）。
- **Build**
  [52673185483](https://github.com/LegspCpd/lc/actions/runs/52673185483)
  **18/18 成功**：仪表盘及 13 个 Linux、4 个 Android 目标。这里只证明交叉
  编译通过，Android 产物没有在本轮安装到真机执行。
- **Acceptance and Release**
  [52673355812](https://github.com/LegspCpd/lc/actions/runs/52673355812)
  **6/6 成功**：`163009696445` 核验测试和暂存产物；`163010203374` 默认
  systemd 安装与真实 Chromium；`163010203376` rootless 普通用户安装与真实
  Chromium；`163010852802` 发布资产；`163011151196` 从公开 Release 下载的
  rootless 安装冒烟；`163011151302` 公开归档的默认 systemd 安装、幂等重部署、
  鉴权边界与自更新冒烟。两档浏览器各实际报告 **2 passed**（默认 **24.8s**，
  rootless **26.1s**），包含既有场景与新 HTTPS 场景。时间只是 Playwright
  场景用时，不是吞吐或抗探测测量。
- 发布日志核对暂存归档并上传后，于 `2026-12-30T03:47:40Z`（Asia/Shanghai
  11:47:40）公开 [v2.19.0](https://github.com/LegspCpd/lc/releases/tag/v2.19.0)。
  GitHub API 的 `releases/latest` 返回该正式版：Release id `503389370`，
  `draft=false`、`prerelease=false`，36 个资产全部 `uploaded`，合计
  **262133920 字节**：17 个 Linux/Android 归档、17 个独立 `.sha256` 文件、
  `SHA256SUMS` 和 `install.sh`。

匿名 HTTPS 下载的 `SHA256SUMS` 为 **1506 字节**，SHA-256
`5635be48346e2c87738f04dd537d722e0231aa986088c67e9fecadae98ade331`；
其 17 行全部与 GitHub API 的对应归档摘要一致。匿名下载的
`lc-linux-amd64.tar.gz` 为 **16096916 字节**，SHA-256
`2cf8e3f379e2a9d733a52df8ecef96438fe6247bb318d93a2b61aaf384aa0760`；
`install.sh` 为 **7862 字节**，SHA-256
`55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`；二者均
与独立摘要/API 及实算一致。读取归档清单见 29 个条目，包含 `lc`、`lcd`、
`lc-user`、`README.md`、`LICENSE`、`docs/PANEL_HTTPS.md` 和本发布说明；主机只
下载、哈希并读取归档，没有执行其中的 Linux/Android 二进制。

公开安装作业的最终日志分别记录：默认档 `Verified published v2.19.0: pinned
binaries, first install, systemd startup, loopback auth boundary, health,
idempotent redeploy and public-release self-update.`；rootless 档
`Verified published v2.19.0 without root: public download, checksum,
rootless startup, profile/version health, auth boundary and cleanup.`。
这些是对实际公开资产的安装/基础运行核验；上述安装冒烟仍以默认回环明文管理
端口为主，HTTPS 入口的真实 Chromium 证据来自标签发布前的同一提交两档场景，
并未冒称公网证书、真实防火墙或长期远程运行演练。
