# lc v2.43.0 — 实验性内层混合后量子握手

发布日期：2026-12-31。

本版在 `transport` 增加默认关闭的独立布尔字段 `lc_inner_hybrid_pq`。
客户端与服务端都显式设为 `true` 时，新 LC-1 会话不再发送经典 169 字节握手，
而是运行固定长度的 `LCQH` 混合握手：临时 X25519 密钥协商与 Go 标准库
ML-KEM-768 的一次封装/解封装共同提供密钥材料，Ed25519 双向身份认证和
AES-256-GCM 记录继续沿用。它不替代外层 TLS 或 QUIC，也不要求任何特定的
载体或 TLS ClientHello 指纹。

```json
"transport": {
  "mode": "grpc",
  "path": "/lc/v1/stream",
  "fingerprint": "firefox",
  "lc_inner_hybrid_pq": true
}
```

## 明确边界

- 这是实验性自有内层格式，不是完整后量子安全、正式安全性证明或独立审计。
  长期身份签名与证书仍是经典算法，没有 ML-DSA-65、后量子证书、混合签名
  或后量子认证结论。ML-KEM-768 用于新的临时密钥封装，不用于身份签名。
  签名上下文、transcript、HKDF 标签和 Finished 均与经典格式域分离，未声称
  兼容 TLS、MLS、Noise 或其它协议。
- 默认及省略字段保持经典 LC-1 逐字节不变。启用端只发送并接受 `LCQH`，
  没有经典握手试跑、能力协商或自动降级；一端启用、另一端未启用时新连接
  失败，本次失败不会回退经典格式。应两端更新并同时显式启用后再重连。
- 新内层字段可与任意载体及指纹（包括浏览器 uTLS 档）组合，与外层
  `lc_tls_hybrid_pq` 独立。外层策略仍只限标准 Go TLS，不自动启用内层；
  内层策略也不改变外层指纹或 TLS 密钥交换。两开关同时开启是两层各自
  混合密钥交换，不是端到端后量子认证。
- 服务端应用后只影响之后建立的 LC-1 内层握手，不主动断开已有已认证会话，
  也不迁移其流量密钥。客户端须重新下载 bundle 或修改配置并重启。`lc init`
  默认模板不启用。旧端严格解析未知字段，即使显式 `false` 也可能拒绝；
  降级前须从两端配置和 bundle 移除字段。可选外层策略或证书轮换不会替代
  重新配置、重启和两端协调。
- 仍不隐藏外层 TLS/QUIC、包长、方向、时序或目标信息，不提供抗主动探测、
  抗流量分析、后量子证书验证、ECH 或性能结论。`lc` 仍是一个实验套件。

线格式、字段、面板提示和兼容口径见
[TRANSPORTS.md](TRANSPORTS.md#22-lc-1-内层混合后量子握手v2430实验性) 与
[PROTOCOL.md](PROTOCOL.md#33-可选内层混合后量子握手v2430实验性)。

## 实现与验证范围

- `internal/lc/inner_pq.go` 实现可选握手。ClientHello 为 1353 字节
  （`LCQH`、版本/套件 2、32 字节 nonce、临时 X25519 公钥、1184 字节
  ML-KEM-768 封装公钥、Ed25519 公钥和 64 字节签名）；ServerHello 为
  1257 字节（nonce、临时 X25519 公钥、1088 字节 ML-KEM-768 密文、服务器
  Ed25519 公钥和 64 字节签名）。服务器签名覆盖完整 ClientHello 与
  ServerHello 未签名部分，客户端验证固定服务器公钥及签名后才解封装并派生。
- 64 字节共享秘密由 X25519 的 32 字节结果与 ML-KEM-768 的 32 字节结果
  串联。`SHA512(CH || SH)` 与固定服务器名摘要共同形成盐，HKDF-SHA256
  以新混合标签派生两个方向 AES-256-GCM 密钥与确认密钥。Finished 为
  `LCQF` + 角色 + HMAC-SHA256 标签，共 37 字节；确认通过后沿用现有记录。
- `internal/lc/transport.go` 的 `TransportConfig.InnerHybridPQ`（JSON
  `lc_inner_hybrid_pq`）默认关闭并随归一化、配置、`GET /api/overview`、
  持久化和 bundle 保留；`internal/lc/crypto.go`、`client.go`、`server.go`
  按两端显式策略分派，没有混合协商。服务端每次新载流使用当前传输快照，
  已准入旧会话不变；面板 API 的通用传输校验、保存、热应用与 QUIC 规则无需
  额外字段特判。
- 面板 `webui/src/types.ts`、`TransportPanel.tsx`、`i18n.ts` 增加独立
  未保存改动比较、提交、状态提示和中英文说明。真实 Chromium 验收检查默认
  未勾选、可同时启用内外混合、刷新保留、切到 Firefox 浏览器指纹仅清除受限
  的外层复选框而保留内层选择、最终 bundle 含新字段；随后用该 bundle 的
  实际已安装客户端经热更新后的中继回显大载荷并检查既有计量。
- `internal/lc/inner_pq_test.go` 覆盖真实 `net.Pipe` 内存握手的固定长度、
  双向加密记录、双向模式错配拒绝、签名/Finished 篡改拒绝、两段共享秘密
  和 transcript 均影响确认标签及经典/混合域分离；还覆盖归一化独立性和
  HTTPS、gRPC、WS、HTTP Upgrade、QUIC 五种载体及两层同时开启时的真实本机
  SOCKS5 CONNECT/TCP 回显。它是回环工程验证，不是独立实现互通、抗量子攻击
  实测或形式化安全证明。

候选托管证据：修订提交 `d89f486f3c2704e037bb612e87641782c2adde34`。
[Test #52913350727](https://github.com/LegspCpd/lc/actions/runs/52913350727)
于北京时间 2026-12-31 14:07:06 开始、14:08:50 完成，Dashboard 类型检查/Vite
（14:07:13–14:07:25）、Linux amd64 测试（14:07:31–14:08:17）以及 Race、
格式化、shell 与浏览器测试语法（14:07:40–14:08:49）三作业全部成功。
[Build #52913350762](https://github.com/LegspCpd/lc/actions/runs/52913350762)
于 14:07:06 开始、14:08:32 完成，Dashboard 和 Linux/Android 共 18 个作业
全部成功（Linux：amd64、386、arm、arm64、loong64、riscv64、s390x、
ppc64、ppc64le、mips、mipsle、mips64、mips64le；Android：386、amd64、
arm、arm64；另含 Build dashboard）。首轮候选的测试切片编译错误已在新提交
修正，上列证据只取该修订的真实托管结果。

正式标签 `v2.43.0` 是附注标签（对象
`173d943d62f9b779a313180814efad6fd3762630`），解引用到提交
`ca48128250409a1f6eff996bff25a6413b3495c3`。该提交的 Linux amd64
Test #52913772867（三作业，14:10:30–14:11:57）与 Build #52913772993
（18/18）已成功；标签自身触发的 Test #52914063432（三作业，
14:12:59–14:15:05）与 Build #52914063424（18/18）也全部成功。

[Acceptance and Release #52914228001](https://github.com/LegspCpd/lc/actions/runs/52914228001)
在同一提交上六个作业全部成功：14:14:11–14:15:51 核验测试并暂存产物；
默认安装真实 Chromium 验收 14:15:53–14:17:19；普通用户 rootless 安装
真实 Chromium 验收 14:15:53–14:17:20；14:17:26–14:18:07 发布带标签
资产；14:18:10–14:18:35 下载公开 Linux 产物并冒烟测试默认安装；
14:18:09–14:18:19 下载公开 Linux 产物并冒烟测试 rootless 安装。
同一标签首次自动运行 #52913982712 时，默认安装作业遇到共享 runner
`listen tcp :443: bind: address already in use`（rootless 作业通过；
发布与下载因依赖被跳过）；随后 #52914228001 重跑同一提交的两个安装
路径及发布链全部通过。此环境瞬时冲突不是协议或应用失败，也没有通过
放宽验收断言绕过。

公开 [v2.43.0 Release](https://github.com/LegspCpd/lc/releases/tag/v2.43.0)
于北京时间 14:18:05 发布，`draft=false`、`prerelease=false`。GitHub
API 返回 36 个已上传资产：17 个 Linux/Android `tar.gz`、17 个对应
`.sha256`、`install.sh` 和 `SHA256SUMS`，总计 269,549,521 字节。
公开下载的 `SHA256SUMS` 17 条摘要逐条匹配 GitHub API 计算的资产摘要，
公开的 17 个 `.sha256` 内容也逐一匹配总清单。Linux amd64 归档大小
16,558,999 字节、SHA-256 `b41b9e5181c9bc92e0d375a67b8aac20491f0edb15610d659a075e0959146e49`；
安装器 `install.sh` 7,862 字节、SHA-256
`55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`；
`SHA256SUMS` 1,506 字节、SHA-256
`078efc446ce6ca10eed61b3f7060a7db86dd636c44c5bedfa88ba9aa81e75122`。
发布后文档提交只回填本节证据，不改代码、协议承诺或已发布资产。
