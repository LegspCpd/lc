# lc v2.13.0 — 实验性 QUIC UDP 包信封

`v2.13.0` 是从 `v2.12.0` 继续演进的实验性增量。它保留 Linux（13 个 Go 目标）
与 Android（4 个 ABI）发布档，在既有的 QUIC/UDP 载体外增加一层**默认关闭**
的 lc 自有数据报信封，并在真实管理面板中提供配置入口。它不是 Hysteria2 或
sing-box 的原生 Salamander 实现，不提供线兼容、独立防重放、抗主动探测保证、
REALITY、原生 QUIC DATAGRAM、TUN 或生产级抗审查承诺。

> **发布后验收补记**：`v2.13.0` 的三类构建测试、两档浏览器验收及资产发布已
> 成功，但默认公网安装冒烟的公开自更新元数据请求两次返回 HTTP 403，整条标签
> 验收未全绿。该历史版本保留且不重写；本页不把发布成功等同于验收全绿。
> 可选元数据令牌与超限提示由 `v2.13.1` 修补，真实失败范围见
> [DEPLOYMENT_SMOKE.md 的 v2.13.0 记录](DEPLOYMENT_SMOKE.md#v2130发布后冒烟发现匿名-api-403由-v2131-补丁修复)。

## 新能力

- **可选的每数据报认证加密**：`transport.lc_quic_packet_obfuscation` 可以是
  `none`（默认）或 `salamander`。后者要求共享密钥
  `lc_quic_packet_password` 去首尾空白后为 16–128 个 UTF-8 字节。两端以
  BLAKE2b-256 对固定域标签和密码派生 256 位密钥，使用 IETF
  ChaCha20-Poly1305 与每份数据报独立的 96 位系统随机 nonce 加密整份 QUIC
  报文。线格式为 `nonce(12) || ciphertext || tag(16)`；明文是
  `padding_len(1) || QUIC_payload || random_padding(0..3)`。总开销 29–32
  字节，是 lc 的自有格式和命名类比，不是原生 Salamander 握手或数据包格式。
- **默认兼容，失败关闭**：省略信封字段或明确设为 `none` 时仍是普通 QUIC
  数据报，旧配置、内层 LC-1 身份认证和记录协议都不变。启用后，截断、认证
  标签错误、非法填充长度、旧密钥报文或明文探测在包装层被消费丢弃，不交给
  quic-go；CSPRNG 失败时不降级为明文。该层没有单独的防重放窗口，也不替代
  TLS 1.3 证书校验或 LC-1 的 Ed25519 双向身份。
- **有界的 MTU 与性能声明**：加密只包裹 QUIC 的 UDP 负载，不改写内层握手、
  多路复用或 SOCKS5 UDP 的可靠流语义。普通 `net.PacketConn` 包装器不向
  quic-go 暴露可启用 DF/ECN/GSO 的套接字能力，因此没有 PMTUD、ECN、GSO
  或批量收发优化；quic-go 保持 1200 字节初始数据报，最坏封装后 1232 字节，
  加 IPv6 头为 1280 字节。填充只到 3 字节，不能据此宣称流量分类抗性、吞吐
  提升或重度混淆；更强的随机填充仍由既有内层记录整形负责。
- **直连、热切换与密钥保护**：QUIC 包信封只适用于 `quic` 模式，客户端从同一
  配置取得字段。非 `quic` 携带任一信封字段、`none` 携带密码、未知模式或
  越界密码会被客户端和服务端拒绝。面板只在 QUIC 模式显示实验性控件，并在
  提交前检查 UTF-8 字节长度。开启、关闭或更换包信封密钥会主动关闭旧 QUIC
  会话，旧密钥数据报不再被接受；客户端应重新下载 bundle 并重启。重复应用
  同一密钥不会仅因包层断线。共享密码进入 `panel.json`、受保护的管理 API
  概览、同步的 `server.json` 和客户端 bundle，不是只在浏览器本地保存的
  秘密；管理员应保护面板会话、配置备份与 bundle。

## 验证与边界

代码、前端、回环集成测试与真实浏览器测试只在 GitHub Actions 中构建和运行。
新增 Go 测试覆盖配置归一化、密码/长度边界、AEAD 随机性与密文完整性、错误
密钥、截断和明文探测拒绝、真实 UDP 包装器丢垃圾后的收发以及密钥轮换；另以
真实加密 QUIC 回环流经 SOCKS5 转发 65773 字节 TCP 回显，核对有效载荷与
传输遥测。面板 API 与持久化测试覆盖拒绝非法组合、合法配置往返、重启恢复及
bundle 下发。真实 Chromium 在默认 systemd 与 rootless 两档检查控件默认值、
短密钥提示、保存后的实验状态提示、刷新后选择与密码值保留，并继续回归现有
传输切换、下载 bundle、真实 gRPC 客户端流量、配额、策略与清理流程。

发布前主分支提交 `9fee333` 的 [Test 52620886180](https://github.com/LegspCpd/lc/actions/runs/52620886180)
3/3 成功，[Build 52620886171](https://github.com/LegspCpd/lc/actions/runs/52620886171)
18/18 成功，[Acceptance and Release 52621105162](https://github.com/LegspCpd/lc/actions/runs/52621105162)
的暂存、默认安装和 rootless 真实 Chromium 全部成功，两档分别报告
`1 passed (21.1s)` 与 `1 passed (23.8s)`；该次由 `main` push 触发，发布与
公开下载作业按预期跳过。正式标签对应的运行、公开资产核验及清理证据在发布
后归档到 [DEPLOYMENT_SMOKE.md](DEPLOYMENT_SMOKE.md)。

真实运行环境仍只有 Ubuntu 24.04 amd64；其余 Linux 目标与 Android 四 ABI
只交叉编译、归档与静态校验，未做 Android 真机运行。包信封是实验性、未经过
第三方安全审计的可选层，没有与 Hysteria2/sing-box 互操作的实测结论，不表示
[LC_VNEXT.md](LC_VNEXT.md) 中其他未实现能力已经交付。公开状态以
[GitHub Actions](https://github.com/LegspCpd/lc/actions)、
[Releases](https://github.com/LegspCpd/lc/releases) 和归档证据为准。
