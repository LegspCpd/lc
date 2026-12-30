# lc v2.29.0 — 实验性原生 Salamander 同格式 QUIC 包层

发布日期：2026-12-30。

这是一个默认关闭的可选包层增量，不新增传输、端口、ALPN、认证方式、依赖或
配置格式。`v2.13.0` 留下的 `salamander` 选项仍然可用，继续表示 lc 自有的
ChaCha20-Poly1305 包信封；新选项 `salamander-native` 在同一个外层位置采用
上游 Salamander 的盐值 XOR 数据报构造。默认 `none`、旧配置、LC-1 会话记录、
SOCKS5、fleet、订阅、访问控制和其它面板功能保持。这里只声明**数据报构造
同格式**，不是完整 Hysteria2 客户端/服务端互操作，也不是新的安全边界。

## 配置和线上格式

两端在 `transport` 中使用相同的档与 PSK；示例仅说明字段，不是生产密钥：

```json
"transport": {
  "mode": "quic",
  "path": "/lc/v1/quic",
  "fingerprint": "golang",
  "lc_quic_packet_obfuscation": "salamander-native",
  "lc_quic_packet_password": "replace-with-a-shared-secret"
}
```

PSK 去除首尾空白后须为 4–1024 个 UTF-8 字节；4 字节下限与上游一致，1024
字节上限是 lc 的本地配置限制，不是上游包格式的限制。另一个选项仍要求
16–128 字节，两个范围不混用。使用新档时，两端都须升级；旧二进制不认识
`salamander-native` 并会拒绝该配置，不承诺自动降级。

对每个交给 UDP 套接字的非空 QUIC 报文明文 `P`，lc 用 `crypto/rand` 取新的
8 字节盐 `S`，计算 `K = BLAKE2b-256(PSK || S)`，发出
`S || (P XOR K 循环重复)`。固定只增加 8 字节，无认证标签或随机填充；最大
明文报文为 `65507 - 8 = 65499` 字节，空报文、超限报文或系统随机源失败不发送。
接收时长度不超过 8 字节的外层数据报在包层丢弃，其余总是解掩码交给 QUIC。
错误 PSK、损坏报文和旧密钥不会被该层认证，须由 QUIC 自身的认证保护拒绝。

包层构造核对自 [apernet/hysteria 的 `extras/obfs/salamander.go`](https://github.com/apernet/hysteria/blob/8dcf134363dfbb333ad7c312a745d463aa8f5218/extras/obfs/salamander.go)
（master 提交 `8dcf134363dfbb333ad7c312a745d463aa8f5218`）。
上游该提交用 `math/rand` 生成盐；lc 用系统 CSPRNG，不改变线上构造。两者
都不提供该层的认证、独立防重放或抗主动流量分析保证。知道 PSK 的人可以
生成或解开外层；隐私和身份仍依赖原有的 TLS 1.3 证书校验与 LC-1 认证。

## 操作、兼容与边界

- 面板传输卡第三项是 `Salamander native (salt XOR)` / `Salamander 原生（盐值 XOR）`；
  它校验自己的 PSK 范围、清除 `none` 时的密钥，并使用已认证的运输配置 API。
  PSK 仍随受保护的 `panel.json`、概览 API、`server.json` 与客户端 bundle，
  不是浏览器本地秘密。原生档文案明确说明没有认证标签或填充，不沿用旧 AEAD
  的口径。
- 包层档或 PSK 改变时，中继关闭已登记的旧 QUIC 会话，重新下载 bundle 并重连。
  legacy 的错误密文在包层丢弃；native 的错误字节交给 QUIC 认证拒绝。两者
  都不发明新的防重放窗口。legacy 的 AEAD、MTU/开销与非法密文行为保持不变。
- 本版没有实现 Hysteria2 的协议/认证/ALPN/拥塞控制，没有 Brutal、Gecko 或
  抗分类实证，也没有运行上游二进制或独立原生对端的端到端互通实验。测试中的
  native 两端都是 lc 的同一新实现，不应当作第三方互操作证书。

完整参数、上游对照和适用范围见 [TRANSPORTS.md](TRANSPORTS.md#实验性可选的-quic-包信封v2130)
与 [PROTOCOL.md](PROTOCOL.md#6-实验性扩展)。下一阶段总表见 [LC_VNEXT.md](LC_VNEXT.md)。

## 实现位置

- [quic_packet.go](../internal/lc/quic_packet.go)：保留 legacy AEAD，增加 native
  盐值生成、掩码、长度边界与档位比较；仅在启用外部包层时使用。
- [transport.go](../internal/lc/transport.go)：配置名称、PSK 上下限、QUIC 模式
  约束与热替换身份；`none`/legacy 保持原值。
- [TransportPanel.tsx](../webui/src/TransportPanel.tsx)、[types.ts](../webui/src/types.ts)、
  [i18n.ts](../webui/src/i18n.ts)：第三档选择、范围校验、双语提示和持久化回显。
- [quic_packet_test.go](../internal/lc/quic_packet_test.go)、[transport_api_test.go](../internal/panel/transport_api_test.go)、
  [panel.spec.js](../e2e/tests/panel.spec.js)：原生构造与边界、配置/凭据/bundle
  持久化、真实浏览器操作及其对后续安装客户端验收的兼容。

## 自动化验证

本机只做静态检查（`gofmt`、`git diff --check`、E2E JavaScript 语法检查），
不以本机替代真实 Go/TypeScript 构建或浏览器。固定金标准向量另用 Python
`hashlib.blake2b(digest_size=32)` 独立计算后写入测试。真实编译、单元、竞态、
回环集成、Dashboard 类型检查、跨平台构建和浏览器验收由 GitHub Actions 执行。

验证状态：待提交并观察托管流水线；正式标签、公开资产和最终 `main` 记录在
实际完成后补入。
