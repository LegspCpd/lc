# lc v2.23.0 — 可选的本地 SOCKS5 用户名/密码认证

发布日期：2026-12-30。这是一个默认关闭的实验性本地入口保护增量，适用于
`lc client` 与 `lc fleet`。它不改变 LC-1 协议、服务器、外层传输、管理面板、
订阅格式或默认无认证兼容性，也不把客户端升级为多用户访问网关。

## 为什么增加这一层

此前本地 SOCKS5 监听只接受无需认证的问候，安全建议是仅监听回环或受保护的
本机通道。`v2.23.0` 允许部署者在显式配置中要求 RFC 1929 用户名/密码，以免
同一主机的普通本地程序直接当作开放代理使用。它是可选防护，不是访问控制
系统的替代品：口令在本地 TCP 上明文传送，配置也没有新增独立的加密密钥库。

## 配置与协议行为

`ClientConfig` 与 `FleetConfig` 顶层新增可选严格字段 `lc_socks_username`、
`lc_socks_password`，JSON 序列化时省略空值。两者同时省略（或均为空）保留
默认无认证；只填一个、非空值搭配空值、或任一按 UTF-8 字节数超过 255 均报错，
错误不回显输入。配置、命令行示例和安全边界详见
[LOCAL_SOCKS5_AUTH.md](LOCAL_SOCKS5_AUTH.md)。

- 默认模式仍选择 SOCKS5 方法 `00`，拒绝不支持的无认证问候，原有 CONNECT
  和 UDP ASSOCIATE 行为不变；没有要求 relay、服务器或对端升级。
- 显式配置后，问候必须提供方法 `02`。即使同时提供无认证，也只选择 `02`；
  缺少 `02` 时返回 `ff` 并关闭。随后读取版本 `01` 的用户名/密码子协商；
  版本错误、零长度、截断或错误凭据均不能进入请求转发，判定失败回复 `01`。
  正常成功回复 `00`，再读取 SOCKS5 请求。
- 直接 `lc client` 使用自己的可选凭据。`lc fleet` 只使用共享入口顶层的一对，
  子 `client.json` 即使含这两个字段也被忽略，不叠加第二层认证。认证在节点
  选择之前完成：无凭据、错误或只说无认证的本地连接不会触发节点探测、推进
  轮转或取得会话；成功后仍沿用原有选择、冷却、恢复、会话和应用生命周期。
- 新字段是严格 schema 的一部分，旧版二进制会拒绝带这些字段的新配置；省略
  字段的旧配置对旧版和新版都保持原行为。口令不进入分享链接、订阅包、远程拉取、
  面板 bundle 或默认初始化模板；fleet 导出只产生各子节点原有链接，不会把
  顶层本地口令写入包。导入后的 fleet 仍默认无认证，需要时另行配置。

## 安全与验证边界

认证只保护本地 SOCKS5 **控制握手**，口令明文传输；它不提供本地 TLS、会话
票据、账户管理、失败计数、锁定、退避、抗离线/在线暴力破解或完整的内存
擦除。能读取配置/进程/调试器或复制部署账户权限的本地攻击者不在防护范围，
不能据此宣称多用户隔离、匿名或抗流量分析。实现对等长凭据使用标准库的
常量时间比较，但帧本身明文携带长度，不承诺隐藏长度或其它时间侧信道。

UDP ASSOCIATE 必须在经认证的控制连接上打开；之后的 UDP 数据报**不逐包携带
认证**，仍只执行原有回环/对端 IP 检查及首个合法数据报锁定端口规则。认证
选项不阻止能访问已建立关联端口的本地进程，不是 UDP 逐包认证或主机防火墙。
仍应仅监听回环或受保护通道，并限制配置、进程和浏览器/代理客户端访问。

本版没有 GUI 配置项，既有真实浏览器验收证明安装与未启用新字段的回归，
不是 RFC 1929 GUI 操作证明。运行证据为 GitHub 托管 Linux amd64 的回环 TCP/UDP
集成和 Go 单元测试；Android 及非 amd64 Linux 仅属于交叉构建范围，没有
Android 真机、公网入口、第三方 SOCKS 客户端矩阵或独立安全审计。

## 实现与测试夹具修正

功能提交 `4919adb5054fd0aefc0945746af0ae524dde1e72` 新增
`internal/lc/socks5_auth.go`、`internal/lc/socks5_auth_test.go`，调整
`Client`/`Fleet` 的私有不可变认证副本、严格配置字段、共享问候协商和已认证
请求分支，并更新 README、PROTOCOL、FLEET 与新增说明。客户端与 fleet 配置中
的字段清空后分别由私有认证对象持有字节拷贝；顶层 fleet 凭据不传给子客户端，
子配置凭据在构造前被清除。

首轮功能提交的托管 Build 18/18 成功，但普通 Test 与 Race 均在
`TestSOCKS5RequiredAuthRejectsMalformedRequest/unsupported_subnegotiation_version`
失败（约 5 秒后 `io: read/write on closed pipe`）。原因是测试夹具的同步
`net.Pipe` 写入等待对端消费全部字节，而生产代码正确地在读到错误版本后提前
拒绝并关闭，来不及消费的尾字节使测试写入报错；不是认证分支接受了错误凭据。
该运行的验收未作为最终证据。

修正提交 `b9c86bfb61524e8f133c8ec639737c15e056da2f` 仅改测试：把手动协商
夹具换成真实回环 TCP4，让内核缓冲完整畸形写入，并对预期拒绝且可能不读取
尾部的回复用例不把写入错误误判为产品失败；截断用例仍等待实际 EOF。同时补
`TestFleetWithoutTopCredentialsIgnoresChildPair`，证明顶层未配置时，即使子
文件有成对凭据，共享入口仍保持无认证且可实际回显。该提交的托管 main 验证：

| 工作流 | 实际结果 |
| --- | --- |
| [Test 52703539673](https://github.com/LegspCpd/lc/actions/runs/52703539673) | 成功，3/3：Dashboard 类型/前端构建、Linux amd64 Go 测试（含 vet）、竞态/格式/脚本/浏览器测试语法。 |
| [Build 52703539638](https://github.com/LegspCpd/lc/actions/runs/52703539638) | 成功，18/18：全部 Linux/Android 目标；Android 只验证交叉构建和归档。 |
| [Acceptance and Release 52703769606](https://github.com/LegspCpd/lc/actions/runs/52703769606) | 成功；暂存与默认、普通用户 rootless 两档真实安装及 Chromium 回归均通过。默认 `4 passed (35.7s)`，rootless `4 passed (31.7s)`。非标签 main 运行按设计跳过发布与公开下载作业。 |

新增 Go 测试覆盖：省略/成对/空值/UTF-8 字节上限/超限/不泄露错误；默认仅
无认证及必需时选择 `02`；正确、错误用户名/密码及混合；不支持方法、子协商
版本错误、零长度、截断；255 字节最大协议帧；`NewClient`/`NewFleet` 的严格
校验、调用者配置不变和内部不留第二份字段；真实回环 TLS 1.3/HTTP 2 中继下
CONNECT 错误凭据及旧式无认证被拒、Unicode 口令成功回显；认证后的 UDP
ASSOCIATE 真实回显；真实 fleet round-robin 下未认证/错误口令不推进选择、
成功连接才推进一次、顶层口令生效且子口令被忽略；无顶层口令时子口令不强制
共享入口认证。测试不构成对所有客户端实现、恶意本机程序或侧信道的验证。

## 包含说明的托管基线与正式发布

包含上述功能说明与验证记录的文档提交
`07d50dd78564bb68886cf30fca2edcd0e093653c` 自己通过了 `main` 的托管验证：
[Test 52704515573](https://github.com/LegspCpd/lc/actions/runs/52704515573)
3/3 成功、[Build 52704515749](https://github.com/LegspCpd/lc/actions/runs/52704515749)
18/18 成功、[Acceptance and Release 52704683757](https://github.com/LegspCpd/lc/actions/runs/52704683757)
安装两档均成功（默认 `4 passed (31.8s)`，rootless `4 passed (35.1s)`）；该非标签
运行按设计只跳过发布和公开下载。随后才在该文档提交上创建带说明的标签对象
`57f5e34db7ad7f3108dde88f5492dc5c0c6a108c` 并推送 `v2.23.0`，没有用较早
功能提交的结果代替标签自己的验证。

标签触发的独立工作流全部成功：[Test 52705358906](https://github.com/LegspCpd/lc/actions/runs/52705358906)
3/3、[Build 52705358917](https://github.com/LegspCpd/lc/actions/runs/52705358917)
18/18；[Acceptance and Release 52705563884](https://github.com/LegspCpd/lc/actions/runs/52705563884)
6/6：

| 标签作业 | 实际结果 |
| --- | --- |
| Verify tests and stage artifacts | 成功，核对对应托管测试和构建结果并暂存发布集。 |
| Default install + real Chromium acceptance | 成功，默认路径和端口的真实安装及清理，`4 passed (29.5s)`。 |
| Rootless user install + real Chromium acceptance | 成功，普通用户真实安装、两档平面回归及卸载，`4 passed (34.1s)`。 |
| Publish tagged release assets | 成功，从已验收暂存集发布正式资产。 |
| Download published Linux release and smoke-test install | 成功，从公开 Release 下载、核验并以 root 配置安装、启动、健康检查、重部署、更新与清理。 |
| Download published Linux release and smoke-test rootless install | 成功，从公开 Release 下载、核验、无 sudo 安装、启动、健康检查与卸载。 |

公开 [v2.23.0 Release](https://github.com/LegspCpd/lc/releases/tag/v2.23.0)
于 2026-12-30 07:48:18 UTC 发布，`isDraft=false`、`isPrerelease=false`。共
36 个资产：17 个 Linux/Android 目标归档、每个归档独立 `.sha256`、汇总
`SHA256SUMS` 和 `install.sh`。可用 `gh release download v2.23.0 -R LegspCpd/lc`
获取。本机只读下载公开的 `lc-linux-amd64.tar.gz`、其独立 `.sha256` 和
`SHA256SUMS`，实际 SHA-256 与两份清单一致：

```text
6165fd9ebaa5cc871fac1fac76f52695d8f5ce94f8bb0b139e27b8338e5423b5
```

公开归档内实际自报 `lc v2.23.0 (07d50dd78564bb68886cf30fca2edcd0e093653c,
built 2026-12-30T07:44:08Z, go1.24.13)`；`lcd` 的版本自报为
`lcd v2.23.0 (commit 07d50dd78564bb68886cf30fca2edcd0e093653c,
built 2026-12-30T07:44:08Z)`。标签默认与 rootless 安装日志的版本/健康检查
同样匹配。托管公开下载冒烟分别输出了 root 安装和普通用户安装的验证成功，
其中包含入口回环认证边界检查；这不是对新增 RFC 1929 功能在公网或 Android
真机上的新增证明，新增协议行为仍由前节所述的托管回环集成测试支持。
