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
