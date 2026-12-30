# lc v2.22.0 — lc 私有订阅包的一次性 HTTPS 拉取

发布日期：2026-12-30。这是仅面向 lc 自己订阅包的实验性 CLI/Go API 增量，
不是在线订阅服务、通用机场订阅客户端、后台自动更新器或新的隧道协议。
默认安装、管理面板、LC-1 中继、数据面传输、客户端 bundle 和既有导入格式
均未改变。

## 为什么增加这一层

`v2.17.0` 已能把启用节点导出为含私钥的 lc 私有链接包，并在新目录物化后交给
`lc fleet`，但把包取到本机仍需调用者另行选择传输方式。`v2.22.0` 让同一套
解析与原子导入前接一次显式 HTTPS GET，使受控部署可以凭系统根或指定私有 CA
拉取完整包，而不必把私钥包先保存在临时公共目录再由 shell 转发。只做一次
明确请求，不引入调度、凭据刷新或对已导入配置的静默修改。

## 命令与行为

```sh
lc subscription fetch \
  -url https://sub.example.test/private-pack \
  -dir /secure/new-fetch-dir \
  -listen 127.0.0.1:1080 \
  -timeout 30s \
  -ca /secure/server-ca.pem \
  -bearer-file /secure/static-bearer

lc fleet -config /secure/new-fetch-dir/fleet.json
```

- `-url`、`-dir` 必填。URL 必须是直接 HTTPS 地址且含非空主机名，可含查询
  参数，不允许 userinfo、fragment 或其它 scheme。`-dir` 与 `-listen` 沿用
  离线导入的规则：目标尚不存在、成功后才成为已导入目录。`-timeout` 默认
  `30s`，范围 `1s..5m`。`SIGINT`/`SIGTERM` 取消进行中的请求。
- `FetchSubscription` 是 Go API，一次调用只做一次有界 GET。它要求最终 HTTP
  `200`，拒绝重定向，不读取环境代理，不自动协商压缩，只接受空或 `identity`
  的 `Content-Encoding`，不要求特定 `Content-Type`。响应在原始线上字节口径
  下限 12 MiB，必须非空且完整通过 `ParseSubscription`；plain 或标准 base64
  的既有上限及逐节点私钥、证书和传输检查仍在前面生效。
- `-ca FILE` 可指向受控 PEM 信任包，最大 1 MiB；一旦显式给出，该次请求用
  它替代系统根，不合并两者。服务器须以该信任链验证的证书证明请求主机名。
  TLS 最低版本为 1.2；没有证书指纹固定、CRL、OCSP、证书透明日志检查或
  对 IP 可达性的限制，不能把任意显式 URL 当成由程序保证的安全目的地。
- `-bearer-file FILE` 可选。它从磁盘静态读取令牌，去掉首尾空白后
  只接受 1..8192 字节的可打印 ASCII 非空白字符，并作为固定
  `Authorization: Bearer …` 头部随唯一请求发送。它不读取令牌环境变量，不
  刷新或撤销令牌，不保证服务器只接受一次。拒绝重定向和代理环境可避免把
  此凭据转发给另一跳；HTTP/2 与普通传输安全语义仍适用。
- 成功响应先在内存里做长度和包格式检查，随后才交给 `ImportFleetSubscription`
  在新的私有暂存目录写节点并原子提交。网络、HTTP、编码或完整包校验失败时
  尚未调用导入器，不创建 `-dir`；成功拿到包但导入失败时沿用导入器的清理
  规则。成功只打印拉取并导入的节点数和新 `fleet.json` 路径，不打印 URL、
  Bearer、原始包或节点私钥。没有把原始响应另存到目标目录的选项。

## 明确的安全与功能边界

响应是完整的客户端能力凭证；HTTPS 保护这一跳，不把包变成加密容器。导入
后的私钥/可选私有 CA 仍以文件保存在新目录，`ImportFleetSubscription` 返回
的配置含相对 `config_file`，需要重新加载解析后再访问节点文件。`_url` 的
query、命令行参数和同机进程可见性应视作秘密；同机恶意进程、root、调试器、
已泄露的终端/备份不在防护范围。错误文本有意去掉可能含 query 的传输错误
详情，只给脱敏分类；服务器仍能看到目标地址、TLS SNI、大致请求/响应大小与
时序，受控私有 CA 不提供匿名性或抗流量分析。

每个成功目录只对应这次一次性操作。再次执行必须指定另一个尚不存在目录；
没有条件 GET、ETag/版本比较、断点续传、缓存、定时轮询、推送、失败自动重试
或热切换运行中 `lc fleet`。不实现 OAuth/登录流程、动态令牌、签发/到期/
撤销、订阅计量、权限映射、证书自动续期或跨设备同步，也不解析 Clash/
sing-box 等第三方格式。新增 CLI 没有面板按钮；既有浏览器验收只证明原安装
和面板回归，不证明新增拉取命令的 GUI 操作或每个 Linux/Android 目标的运行
行为。没有第三方安全审计。

## 实现与修复

功能提交 `80ad854fe2a09a87fcbda51fc368d65e9fe6e059` 新增
`internal/lc/subscription_fetch.go`、`internal/lc/subscription_fetch_test.go`，
并修改 `cmd/lc/main.go` 的 `subscription fetch` 子命令及用法说明。它复用
`ImportFleetSubscription` 和 `ParseSubscription`，不改线协议、证书格式、
传输实现或服务端。

首轮托管验证中，功能提交的 Build 成功而 Test 暴露了两个测试夹具假设：
导入器返回的节点路径需要重新加载 fleet 后才是可 stat 的绝对路径；两个
`httptest.NewTLSServer` 使用相同的测试证书，不能把另一个服务器当作不相关
CA。修正提交 `dacb4a464405c553b6c4bc847db137e2612bf5d7` 只修正测试：
通过 `LoadFleetConfig` 核对导入节点文件，并现场生成独立 ECDSA P-256
不相关 CA。此前从失败 Test 派生的验收按依赖条件跳过/失败，不作为最终证据。

## 功能提交的托管验证

全部 Go 编译、测试、竞态检查、浏览器回归及构建只在 GitHub Actions runner
执行，本机只做格式、语法和差异静态检查。修正提交 `dacb4a4` 的 `main` 推送：

| 工作流 | 实际结果 |
| --- | --- |
| [Test 52694334475](https://github.com/LegspCpd/lc/actions/runs/52694334475) | 成功，3/3：Dashboard typecheck + Vite、Linux amd64 Go 测试（含 vet）、竞态/格式/脚本及浏览器测试语法。 |
| [Build 52694334632](https://github.com/LegspCpd/lc/actions/runs/52694334632) | 成功，18/18：控制台及全部 Linux/Android 目标。Android 只验证交叉构建和归档。 |
| [Acceptance and Release 52694494613](https://github.com/LegspCpd/lc/actions/runs/52694494613) | 成功；测试后暂存安装、默认与 rootless 两档真实安装及 Chromium 均通过。默认 `4 passed (28.5s)`，rootless 普通用户 `4 passed (35.2s)`。非标签 `main` 运行按设计跳过发布及公开下载作业。 |

新增测试以真实回环 TLS 覆盖 plain/base64 成功拉取、查询参数送达、Bearer
读取和缺省不带凭据、自定义私有 CA、系统根及独立不相关 CA 拒绝、抓取后重新
加载导入 fleet 并核对私有节点文件、代理环境被忽略、拒绝重定向及不转发凭据、
非 200/压缩/空响应/坏包/声明或流式超限拒绝、真实超时及取消分类、非法 URL
和文件边界在联网前失败且不回显秘密。验收继续检查既有安装和面板，不执行
新增 CLI 操作，也不把一次回环成功当作公网 CA、代理绕过或恶意端点审计。

## 正式标签与公开产物

包含功能说明的文档提交 `a0641de350cf0d3a0b05d14ca68f70d9a4d553dd` 先通过
`main` 的 [Test 52695765412](https://github.com/LegspCpd/lc/actions/runs/52695765412)
（3/3）、[Build 52695765278](https://github.com/LegspCpd/lc/actions/runs/52695765278)
（18/18）及 [Acceptance 52695938780](https://github.com/LegspCpd/lc/actions/runs/52695938780)
（默认与 rootless 均通过；非标签运行按设计不发布），随后才创建带说明的标签
对象 `60877aa09fdf74d12e229608e8f2bbe7e1f355e7` 并推送 `v2.22.0`；标签
指向该文档提交。最终标签不必以较早功能提交的结果代替自己的托管结果。

标签触发的独立工作流中，[Test 52696691186](https://github.com/LegspCpd/lc/actions/runs/52696691186)
3/3 成功，[Build 52696691152](https://github.com/LegspCpd/lc/actions/runs/52696691152)
18/18 成功。[Acceptance and Release 52696868988](https://github.com/LegspCpd/lc/actions/runs/52696868988)
的第一次尝试未通过默认安装作业：该次托管 runner 上的基础设施进程
`outbound-proxy` 已监听 `127.0.0.2:443`，与产品按默认配置监听的 `:443`
冲突，`lcd` 报 `bind: address already in use`；不是本版拉取逻辑或浏览器的
断言失败。同一运行中 rootless 作业成功，发布及公开下载作业因未满足依赖而
未执行，不能把第一次尝试当作发布证据。未修改代码或测试条件，重新运行同一
标签工作流的第二次尝试全部 6/6 成功：

| 标签重跑作业 | 实际结果 |
| --- | --- |
| Verify tests and stage artifacts | 成功，验证对应托管的测试与构建结果并暂存发布集。 |
| Default install + real Chromium acceptance | 成功，默认路径/端口真实安装及清理，`4 passed (30.2s)`。 |
| Rootless user install + real Chromium acceptance | 成功，普通用户真实安装、控制面/数据面回归及卸载，`4 passed (29.4s)`。 |
| Publish tagged release assets | 成功，从已验收的暂存集发布正式资产。 |
| Download published Linux release and smoke-test install | 成功，从公开 Release 下载、校验、以 root 配置安装并清理。 |
| Download published Linux release and smoke-test rootless install | 成功，从公开 Release 下载、校验、以普通用户安装并清理。 |

公开 [v2.22.0 Release](https://github.com/LegspCpd/lc/releases/tag/v2.22.0)
于 2026-12-30 06:51:24 UTC 发布，不是草稿或预发布。共 36 个资产：17 个
Linux/Android 目标归档、各归档的独立 `.sha256`、汇总 `SHA256SUMS` 和
`install.sh`。可用 `gh release download v2.22.0 -R LegspCpd/lc` 获取。
本机另从公开资产下载 `lc-linux-amd64.tar.gz`、其独立 `.sha256` 和
`SHA256SUMS`，核对独立校验通过且两处归档摘要均为
`77f53689070af4a60110865a417fb028fe84ea958c47d4064be736597aeb6675`。
默认/rootless 标签安装日志中的二进制自报
`lc v2.22.0 (a0641de350cf0d3a0b05d14ca68f70d9a4d553dd, built 2026-12-30T06:42:30Z, go1.24.13)`，
`lcd` 报告相同版本、提交与构建时间。

Linux 其他架构与 Android 仅在本版说明的托管构建范围内，Android 交叉构建与
归档不等于真机运行验收。运行时证据是上述 Ubuntu amd64 的安装/浏览器测试和
公开归档两档安装冒烟；没有对新增 `lc subscription fetch` 做真实公网服务、
第三方客户端、Android UI 或生产订阅服务端到端证明，也没有独立审计。
