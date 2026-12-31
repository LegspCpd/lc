# lc v2.42.0 — 实验性外层 TLS 混合后量子密钥交换

发布日期：2026-12-31。

本版在 `transport` 增加默认关闭的实验性布尔字段 `lc_tls_hybrid_pq`。
设为 `true` 时，启用端限定标准 Go TLS 的新握手使用 TLS 1.3、唯一密钥
交换组 `X25519MLKEM768`（X25519 与 ML-KEM-768 的混合组），并禁用会话
票据。策略适用于 `golang` 指纹下的 `https`、`grpc`、`ws`、
`httpupgrade` 和 `quic` 五种外层载体；QUIC 仍保留自身的 `lc-quic-v1`
ALPN。这是对现有传输的一个可选策略增量，不是新的 LC 线协议、独立后量子
模式或多协议实现。

```json
"transport": {
  "mode": "https",
  "path": "/lc/v1/stream",
  "fingerprint": "golang",
  "lc_tls_hybrid_pq": true
}
```

推荐客户端和服务端都升级到 `v2.42.0` 并显式设置 `true`，同时保持原模式、
路径、证书、CA 与 LC 身份一致。服务端在面板应用后只对新 TLS 握手生效；
客户端须取得新 bundle（或手工更新配置）并重启/重连。lc 不新增能力协商、
线协议标记或经典密钥交换自动回退。

## 明确边界

- 只限制外层握手的密钥交换。证书签名与认证仍是经典算法；LC-1 内层仍是
  X25519+Ed25519，记录、身份、访问控制与配额等保持原样。本版没有
  ML-DSA-65、后量子证书认证、内层后量子迁移、ECH 或完整后量子路径，
  也没有抗探测、吞吐或密码学审计结论。
- `lc_tls_hybrid_pq: true` 只允许搭配 `fingerprint: "golang"`；浏览器
  uTLS 档不执行该策略，服务端归一化拒绝该组合。面板在切到非 `golang`
  档时自动取消并禁用复选框，切回后保持未勾选，由操作者明确重新选择。
- 限制只作用于之后建立的新握手，不主动断开已有 TLS、HTTP/2、gRPC、WS
  或 QUIC 连接，也不让连接池复用的旧会话重新握手。旧 bundle、旧客户端
  进程和已运行的服务端不会自动迁移；证书轮换或可选远程管理面板也不因
  本开关替代原有配置、热重载或独立 mTLS 策略。
- 开启只接受混合组的端点与仅经典或其它不兼容组的对端握手会失败，不会
  自动降级。不过 Go 工具链自身可能默认提供该混合组，因此未设置开关的
  对端也可能恰好完成握手；成功握手不能证明两端都显式启用了策略。
- 省略字段与 `false` 在本版保持原有 TLS 行为。旧版 lc 对未知字段使用
  严格 JSON 解析，连显式 `false` 也可能拒绝；降级前要从两端配置和
  客户端 bundle 移除该字段。面板保存会持久化策略并即时更新新握手的
  动态配置，但不会把策略写进已经下载的旧 bundle 或其它客户端进程。

字段、错误模式、面板提示及兼容口径详见
[TRANSPORTS.md](TRANSPORTS.md#21-外层-tls-混合后量子密钥交换v2420实验性)。

## 实现与验证范围

- `internal/lc/transport.go` 增加 `TransportConfig.TLSHybridPQ`，JSON 名称
  为 `lc_tls_hybrid_pq`，归一化仅允许 `golang`；默认值保留旧行为。
  `internal/lc/outer_tls_pq.go` 的 `RequireHybridPQOuterTLS` 强制 TLS 1.3、
  唯一 `tls.X25519MLKEM768` 组并禁用票据，不改变证书或内层握手。
  `internal/lc/client.go` 与 `cmd/lc/main.go` 在启用时把策略应用到标准
  Go TLS 入口，包括 QUIC 沿用的克隆配置。
- 托管面板的 `internal/panel/bootstrap.go` 为中继 TLS 安装动态回调；
  `internal/panel/app.go` 每次新 ClientHello 按持久配置返回独立受限配置，
  保留原证书与 ALPN。QUIC 专用 TLS 基配置保留 `lc-quic-v1` 并绑定同一
  回调；管理面板 HTTPS 仍使用自己的配置。传输 API 继续验证、持久化并
  应用完整设置，不保存不兼容的指纹组合。
- 面板 `webui/src/types.ts`、`TransportPanel.tsx`、`i18n.ts` 增加可选
  布尔字段、未保存改动比较、表单校验/提交、英文和中文说明。真实安装的
  Chromium 验收另外检查它默认关闭、仅在 Go 档可用、通过界面应用保存并
  刷新恢复、切到浏览器档自动清除并禁用，以及随后保存的 bundle 状态。
- `internal/lc/outer_tls_pq_test.go` 覆盖归一化策略、配置约束、真实本地
  HTTPS 握手的双端启用/经典控件/两个不兼容方向，以及五种标准 Go TLS
  载体在两端启用后经 SOCKS5 CONNECT 回显大帧并确认对应载体的已接受
  会话计数增长。`internal/panel/relay_tls_pq_test.go` 以回调断言检查
  开关前后 HTTP 与 QUIC 返回配置的版本、唯一组、禁票、证书和 ALPN；
  它不是独立实现的互操作测试，也没有在面板测试内另建真实握手。
- 本机只执行 `gofmt`、`git diff --check` 与 `node --check
  e2e/tests/panel.spec.js`。完整编译、go vet、Linux 测试与竞态、跨平台
  构建、仪表盘 typecheck/Vite 和真实安装验收均只在 GitHub Actions 执行。
  没有新增第三方依赖、公网主机、外部代理或发布制品数量。

## 候选托管证据

候选实现提交 `1b64d5f`（`feat(lc): add opt-in hybrid post-quantum outer
TLS key exchange`）的公开流水线如下，时间为 UTC：

| 候选流水线 | 实际结果 |
| --- | --- |
| [Test 52905222001](https://github.com/LegspCpd/lc/actions/runs/52905222001) | 成功，`2026-12-31T05:01:30Z` 更新；三个作业全部成功：Dashboard typecheck/Vite（`05:00:08Z`）、Linux amd64 测试（`05:01:07Z`）、竞态/格式/脚本/浏览器测试语法（`05:01:30Z`）。 |
| [Build 52905221975](https://github.com/LegspCpd/lc/actions/runs/52905221975) | 成功，`2026-12-31T05:01:01Z` 更新；18/18 作业成功，包含嵌入仪表盘、Linux 与 Android 各目标构建及发布制品上传。 |

这些候选结果是单元、回环集成、竞态和跨平台编译证据。正式标签触发的真实
安装、Chromium 和公开下载验收及资产摘要，在发布后记录于
[v2.42.0 Release](https://github.com/LegspCpd/lc/releases/tag/v2.42.0)
和本仓库发布文档的验证提交；不将回环结果表述为抗量子攻击实测、完整
后量子安全或公网性能。
