# lc v2.20.0 — HTTPS 管理入口的可选客户端证书门禁

发布日期：2026-12-30。此版本是默认关闭的实验性管理面增量，不是完整远程访问
网关，也没有改变默认回环管理入口、LC-1 中继或客户端 bundle。

## 为什么增加这一层

`v2.19.0` 的可选 HTTPS listener 只验证服务端证书；能到达该端口且能完成普通
TLS 握手的客户端就能进入同一个登录/首次设置页面。`v2.20.0` 允许部署者额外
指定**自己控制的客户端 CA 信任包**：只有出示由该包验证、用途为客户端认证的
有效证书，HTTPS 握手才继续。它是在应用登录前增加的网络门禁，不是替代强管理
密码、CSRF 或主机访问控制。

## 配置与行为

```sh
lcd \
  -panel-tls-listen 0.0.0.0:8443 \
  -panel-tls-cert /etc/lc/dashboard-cert.pem \
  -panel-tls-key /etc/lc/dashboard-key.pem \
  -panel-tls-client-ca /etc/lc/dashboard-client-ca.pem
```

- 新增 `-panel-tls-client-ca` / `LC_PANEL_TLS_CLIENT_CA`，默认空，不要求客户端
  证书。只在显式开启 HTTPS listener 时生效；仅设置 CA 而不开启 listener 会被
  拒绝，不会悄悄退回无客户端认证。
- 独立服务端证书与私钥仍必须成对配置。客户端信任包不含客户端私钥；它不自动
  合并系统或公共根。部署者可给不同操作员签发各自身份，但 lc 不把证书主题映射
  为管理员身份，没有按人授权或 `mTLS + 登录` 的第二个角色层。
- CA 文件只接受 `CERTIFICATE` PEM 块，至少一个，不能混入私钥块或尾随非 PEM
  数据。每个根须有 CA 基本约束、`keyCertSign` 且在启动时当前有效；不满足即
  拒绝启动。多根可拼在一个包内；握手中还会按 TLS 规则检查客户端证书的签名、
  有效期与客户端认证用途。以上是启动/握手的显式信任验证，不是证书生命周期
  管理。
- 显式 CA 仅门禁该 HTTPS listener，包括健康接口和首次设置。默认回环明文入口
  **继续运行，不受保护**；中继的 TLS 配置不写 `ClientCAs` / `ClientAuth`，
  LC-1 连接和客户端 bundle 不受影响。HTTPS 上完成 mTLS 后仍走原来的登录和
  CSRF，首次设置也可在这个受门禁的入口完成。
- 两种安装器只为新安装的 `lc.env` 加空 `LC_PANEL_TLS_CLIENT_CA=`，不覆盖旧
  文件，不签发证书、不自动改防火墙。CA 在 `lcd` 启动时读取；没有热重载、自动
  轮换、CRL/OCSP 查询、证书上传页面或 ACME。已经建立的连接不会因新文件出现
  而被改写，计划撤销应结合重启/门禁和客户端侧策略；公网可信签发、硬件令牌和
  其他浏览器均未纳入实测范围。

完整变量、OpenSSL 测试 CA/客户端示例及边界见
[PANEL_MTLS.md](PANEL_MTLS.md)。基础 HTTPS listener 的行为与限制仍见
[PANEL_HTTPS.md](PANEL_HTTPS.md)。

## 实现范围

功能提交 `7db66c1f3542ef255dfb12becb3dbf6d79f9a2ba` 修改了
`internal/panel/mtls.go`、`internal/panel/bootstrap.go`、`cmd/lcd/main.go`、
两种部署脚本和新增测试。标准库 `crypto/tls` 使用 TLS 1.3 的
`RequireAndVerifyClientCert` 与显式 `ClientCAs`；这只是对既有实验性 HTTPS
入口的访问门禁，不改协议前缀、传输格式、订阅、路由或客户端身份。

## 功能提交的托管验证

以下测试均只由 GitHub Actions 的 Ubuntu runner 执行，本机仅做格式及静态
检查。提交 `7db66c1` 的 `main` 推送结果：

| 工作流 | 实际结果 |
| --- | --- |
| [Test 52679798453](https://github.com/LegspCpd/lc/actions/runs/52679798453) | 成功，3/3：Dashboard typecheck + Vite、Linux amd64 Go 测试、竞态/格式/脚本语法。新增 Go 测试覆盖有效客户端证书、无证/非信任签发者/错误用途/过期客户端证书拒绝、仅客户端认证用途、多根、缺失或非法 PEM、非 CA/过期 CA、无语义尾随数据、仅 CA 无 listener 和独立中继配置不受影响。 |
| [Build 52679798389](https://github.com/LegspCpd/lc/actions/runs/52679798389) | 成功，18/18 个 Linux/Android 目标全部构建。 |
| [Acceptance and Release 52679956586](https://github.com/LegspCpd/lc/actions/runs/52679956586) | 成功；验证测试/暂存产物、默认与 rootless 两档真实安装及 Chromium 均成功。两档各 `3 passed`，分别为 `(30.5s)` 与 `(31.5s)`。此为非标签 `main` 运行，发布与公开产物下载作业按设计跳过。 |

两档浏览器测试都实际启动了安装后的 `lcd` 与独立临时安装，用 OpenSSL 现场
签发私有 CA 和客户端证书。每档既检查持证 HTTPS 请求成功、无证 HTTPS 请求被
拒、同进程明文健康接口仍可用，也让真实 Chromium 携带客户端证书完成首次设置、
版本档案、刷新、Secure 会话及无页面错误检查。它们不是对公网 CA、客户端硬件
密钥、CRL/OCSP 或抗流量分析能力的声明。安装包为 Linux amd64 托管运行环境；
其余 Linux/Android 目标属于交叉构建验证，未运行 Android 设备实测。

## 正式标签与公开产物

说明提交 `ce1fb31522eb92e05876b01ebefa8fd562c7c935` 先经 `main` 的
[Test 52680935908](https://github.com/LegspCpd/lc/actions/runs/52680935908)、
[Build 52680935936](https://github.com/LegspCpd/lc/actions/runs/52680935936)
和 [Acceptance 52681099549](https://github.com/LegspCpd/lc/actions/runs/52681099549)
的测试、18 项构建与两档真实安装/Chromium 验证，再在该提交上创建注解标签
`v2.20.0`（标签对象 `7a348e46bbaec433c16f5820146df26f28c9566f`）。正式标签的
[Test 52681711435](https://github.com/LegspCpd/lc/actions/runs/52681711435)
3/3、[Build 52681711444](https://github.com/LegspCpd/lc/actions/runs/52681711444)
18/18 与
[Acceptance and Release 52681870104](https://github.com/LegspCpd/lc/actions/runs/52681870104)
**6/6** 全部成功：

- 暂存产物校验成功；默认安装与真实 Chromium 报告 `3 passed (30.0s)`，rootless
  普通用户安装与真实 Chromium 报告 `3 passed (26.4s)`。两档都实际运行了新增
  mTLS 场景，而非仅跑旧的 HTTPS 回归。
- 发布作业从已验收的暂存集校验 `SHA256SUMS` 后创建非草稿、非预发布的
  [公开 Release `v2.20.0`](https://github.com/LegspCpd/lc/releases/tag/v2.20.0)
  （标题 `lc v2.20.0`，发布时间 `2026-12-30T04:54:49Z`）。GitHub API 核对为
  **36 个公开资产**：17 个 Linux/Android 归档、17 个逐归档 `.sha256`、
  `SHA256SUMS` 和 `install.sh`。
- 两个仅消费公开标签的运行均成功下载安装并清理：默认档
  `163039948109` 离线核验归档摘要/固定二进制，完成 systemd 安装与健康、回环
  认证边界、幂等重部署及公开 Release 自更新；rootless 档 `163039948137`
  核验公开下载与摘要，在不写 `/etc/lc`、`/var/lib/lc`、`/usr/local/bin/lc`
  的情况下启动普通用户服务，检查版本/档位健康、未登录边界、卸载与残留清理。

标签运行与公开产物核验如上；本记录没有把预览运行、交叉编译或回环浏览器
测试冒充为独立安全审计、公网 CA 验证或长期公网部署结论。
