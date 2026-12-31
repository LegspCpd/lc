# lc v2.44.0 — 实验性独立 ML-DSA-65 内层身份

发布日期：2026-12-31。

本版在 `v2.43.0` 默认关闭的内层混合握手上，增加默认关闭、手工配置的
**独立 ML-DSA-65 双向身份认证**。两端显式开启 `transport.lc_inner_hybrid_pq`
并配置成对的身份材料后，新 LC-1 会话使用自有 `LCMH` 版本 3/套件 3 握手：
临时 X25519 + ML-KEM-768 密钥封装继续提供共享秘密，双方在保留 Ed25519 签名
的同时，各自再以独立的 ML-DSA-65 私钥签名并用对端预置公钥验证。两条签名
路径都通过后，双方用新域的 `LCMF` 确认并进入原有 AES-256-GCM 记录层。
它替代的只是这一新握手的签名组合，不是外层 TLS 证书、现有记录格式或整个
套件。

## 启用方式与默认行为

1. 生成互不复用的种子：服务端、每个客户端各运行一次
   `lc mldsa-keygen -out NEW_FILE`。命令仅新建一个 `0600` 文件保存标准
   base64 的 32 字节 ML-DSA-65 seed，并向标准输出打印标准 base64 公钥。
   它不覆盖已有文件、不改任何配置、不加密或托管私钥。
2. 服务端在 `server.json` 顶层配置自己的 `lc_mldsa_identity_file`，并在
   `lc_mldsa_clients` 中为现有 `clients` 的**每个**允许客户端 ID 固定一个
   ML-DSA-65 公钥（由该客户端生成，不是服务端公钥）。
3. 客户端在 `client.json` 顶层成对配置自己的 `lc_mldsa_private_key_file`
   与 `lc_server_mldsa_public_key`（服务端生成并交给客户端的公钥）。
4. 两端同时设置 `"lc_inner_hybrid_pq": true`，保持原有载体、路径、指纹、
   Ed25519 身份与 TLS 信任一致，然后协调重启两端。不要仅在一端或仅配置一半字段。

```json
// 服务端顶层新增字段示例；键只是示意，不是可直接使用的密钥。
"lc_mldsa_identity_file": "server-mldsa.key",
"lc_mldsa_clients": {
  "<existing-ed25519-client-id>": "<该客户端的 base64 ML-DSA-65 公钥>"
}
```

```json
// 客户端顶层新增字段示例。
"lc_mldsa_private_key_file": "client-mldsa.key",
"lc_server_mldsa_public_key": "<服务端的 base64 ML-DSA-65 公钥>"
```

省略全部新字段时，默认仍是原 Ed25519+LC-1 行为；只开
`lc_inner_hybrid_pq: true` 而不用新字段时仍是 `v2.43.0` 的 `LCQH`/`LCQF`。
任何一端只配置部分新字段、在未开启内层开关时配置密钥、公钥/seed 非法、
服务端有遗漏或未知客户端 pin 均使构造失败。ML-DSA seed 与 Ed25519 种子
独立，不能从既有密钥推导。完整格式见
[TRANSPORTS.md](TRANSPORTS.md#23-独立-ml-dsa-65-内层身份v2440实验性) 与
[PROTOCOL.md](PROTOCOL.md#34-可选独立-ml-dsa-65-身份认证v2440实验性)。

## 明确边界

- 这是 lc 自有的实验握手组合，不是标准化协议、完整后量子安全证明、FIPS
  认证、独立密码学/互操作审计或抗主动探测结论。新身份签名使用 ML-DSA-65，
  但握手**仍强制经典 Ed25519**，密钥交换仍是 X25519+ML-KEM-768 混合，
  记录仍是 AES-256-GCM。不能将启用本档描述为纯后量子或对全部协议字段的
  后量子保证；也没有后量子证书、ECH 或外层 TLS 后量子身份。
- 没有能力协商、旧握手试跑或自动回退。`v2.44.0` 启用端只发送 `LCMH` v3；
  旧 `v2.43.0`/经典端、只配一端、错误 pin、错配内层设置、Signature/Finished
  或消息篡改均在本次新握手失败，不会静默降为 `LCQH` 或经典格式。已建立的
  会话不热迁移或被主动断开。旧端严格 JSON 解析会拒绝未知字段；回退前须从
  两端配置及 bundle 移除新字段并协调重启。
- 服务端在启动时读入 ML-DSA 私钥和 pin。`ReloadClients` 可移除客户端，
  但任何无对应既有 pin 的新增/替换都会使整个重载拒绝并保留旧状态；增加、
  轮换或换 pin 须同步配置并重启。当前面板不生成或编辑这些字段，下载的
  client bundle 不含 ML-DSA 私钥、公钥 pin 或服务端 `lc_mldsa_clients`。
  该档面向手工维护的 `server.json`/`client.json`；启用后直接使用面板新建
  或轮换客户端不会自动下发所需 pin，不能假设该工作流可用。面板现有传输
  开关、通用配置和默认 bundle 保持原行为。
- 本版没有为这个手工档新增真实浏览器流程；标签发布仍会回归既有的默认安装
  和 rootless 安装浏览器验收，但它不证明已手工配置 ML-DSA-65 的面板链路。
  回环测试也不能替代独立实现互通、抗量子攻击测量、侧信道评估或正式审计。
- 新增签名增加握手报文字节，不改变记录、流复用、QUIC 数据报、配额、限速或
  整形格式。它不隐藏外层 TLS/QUIC、SNI、目标、包长、方向或时序，不保护
  端点文件系统；seed 文件本身不是加密密钥容器。

## 实现与验证范围

- `internal/lc/mldsa_identity.go` 使用 CIRCL `sign/mldsa/mldsa65`，生成独占
  `0600` 的 32 字节 seed 文件，并加载私钥与规范公钥。客户端两项与服务端
  两项成对校验；服务端为每个当前允许的 Ed25519 客户端按原始公钥建立独立
  ML-DSA pin 表。既有 renew/rotate 路径不自动生成、修改或轮换这些材料。
- `internal/lc/inner_mldsa.go` 实现固定长度格式：ClientHello 4662 字节
  （未签名 1289 + Ed25519 64 + ML-DSA-65 3309），ServerHello 4566 字节
  （未签名 1193 + 64 + 3309）；magic `LCMH`、版本/套件 3、Finished `LCMF`。
  Ed25519 与 ML-DSA-65 使用各自的域分隔签名上下文；服务端签名覆盖完整 CH
  与未签名 SH，客户端签名覆盖未签名 CH。双签通过后才进行共享秘密与确认，
  两个方向记录密钥和确认密钥使用 `LC1 hybrid-mldsa ...` 新标签，与 v1/v2
  分离。`internal/lc/config.go`、`client.go`、`server.go` 接入新字段、
  构造器、冻结 pin 与重载约束；`cmd/lc/main.go` 增加 `mldsa-keygen`。
- `internal/lc/mldsa_identity_test.go` 覆盖 keygen 文件格式/独占/权限/
  无效输入、严格 JSON 往返、相对路径解析、成对字段与开关依赖、服务端未知
  或缺失 pin、重载拒绝无 pin 新身份且不改变原状态、可移除已有身份。真实
  回环 `inner_mldsa_test.go` 与 `inner_mldsa_integration_test.go` 使用独立
  生成的密钥、正常 TLS/SOCKS/回显及字节计数，覆盖成功回显、错误服务端与
  客户端 pin 拒绝、经典/v2/v3 错配、签名字节/Finished 篡改、错误角色/长度、
  共享秘密与 transcript 域分离。它们不使用本地 Go 构建，也不代替外部安全审查。

## 托管测试、发布与公开证据

实现提交为 `a16b83f604f3722f428738dc88150168980081ab`（初始 ML-DSA-65
身份实现）；其 Build 成功，但 Test 暴露了新回环夹具的值/指针实参两处错误及
一个未使用变量，修复提交为
`4cf27431b541ca986949b355d9f65936ba52d8cf`。所有编译、竞态、测试、真实
安装验收与构建只在 GitHub Actions 执行，本地仅做静态格式化与差异检查。

候选修订 Test [#52919400351](https://github.com/LegspCpd/lc/actions/runs/52919400351)
于北京时间 2026-12-31 14:55:23 开始、14:57:27 完成，三作业全部成功：
Dashboard 类型检查/Vite（14:55:29–14:55:39）、Linux amd64
测试（14:55:45–14:56:38）以及 Race/格式化/shell/浏览器测试语法
（14:55:46–14:57:26）。Build
[#52919400367](https://github.com/LegspCpd/lc/actions/runs/52919400367)
于 14:55:23 开始、14:56:36 完成，Dashboard 与覆盖 Linux/Android 的
18 个作业全部成功。main 推送的验收
[#52919550228](https://github.com/LegspCpd/lc/actions/runs/52919550228)
也成功完成暂存以及默认/rootless 两条真实 Chromium 验收；非标签运行按设计
跳过了发布和公开下载作业，不能当作正式发布证据。

### 正式标签与公开产物

附注标签 `v2.44.0` 指向文档提交
`e9630ec7348f37032c045f7b66930b3143cc3395`，其代码内容即上述修复提交。
正式标签触发的 [Test #52921178515](https://github.com/LegspCpd/lc/actions/runs/52921178515)
于北京时间 15:09:22 开始、15:12:01 完成，三个作业全部成功：
Dashboard 类型检查/Vite（15:09:25–15:09:47）、Linux amd64
测试（15:10:30–15:11:11）、Race/格式化/shell/浏览器测试语法
（15:10:30–15:12:00）。[Build #52921178563](https://github.com/LegspCpd/lc/actions/runs/52921178563)
于 15:09:22 开始、15:10:39 完成，18 个作业全部成功；其 Dashboard
与 Linux/Android 目标构建产物无失败项。

[Acceptance and Release #52921351465](https://github.com/LegspCpd/lc/actions/runs/52921351465)
于 15:10:41 开始、15:15:43 完成，六个作业全部成功：

| 作业 | 北京时间 | 验证内容 |
| --- | --- | --- |
| Verify tests and stage artifacts | 15:10:48–15:12:48 | 核对测试结果并暂存发布制品 |
| Default install + real Chromium acceptance | 15:12:50–15:14:31 | 默认/root 安装与真实浏览器验收 |
| Rootless user install + real Chromium acceptance | 15:12:50–15:14:34 | 普通用户安装与真实浏览器验收 |
| Publish tagged release assets | 15:14:40–15:15:16 | 发布正式标签资产 |
| Download published Linux release and smoke-test install | 15:15:18–15:15:43 | 下载公开 Linux 产物并实装、卸载 |
| Download published Linux release and smoke-test rootless install | 15:15:18–15:15:25 | 无 sudo 下载、安装并卸载 |

公开 Release [lc v2.44.0](https://github.com/LegspCpd/lc/releases/tag/v2.44.0)
（ID `505035718`）于 15:15:13 发布，非草稿、非预发布。GitHub API 报告
**36 个资产、272370735 字节**：17 个 Linux/Android 目标压缩包、对应的
17 个独立 `.sha256`、总表 `SHA256SUMS` 与 `install.sh`。本次另行从公开
Release 下载全部 36 个文件：17 个压缩包均通过 `sha256sum -c SHA256SUMS`；
再将每个本地文件的 SHA-256 与 GitHub API 的 `digest` 逐一比较，
36 项全部一致、零不匹配。作为定位值，公开
`lc-linux-amd64.tar.gz` 的 SHA-256 是
`e930dc2f174abf751080d3aee3defcec63848fbbe81709436e500687bad63a40`，
`install.sh` 是
`55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`。
这些证据确认测试、安装、公开下载与校验链通过；不改变上文实验范围和
手工配置档未被真实浏览器专门验收的边界。
