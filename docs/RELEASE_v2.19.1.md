# lc v2.19.1 — 过期握手改用调用方截止错误

发布日期：2026-12-30。`v2.19.1` 是 `v2.19.0` 的维护补丁，不新增协议、
配置字段或平台，可选 HTTPS 面板的用法与限制仍见
[v2.19.0 发布说明](RELEASE_v2.19.0.md) 和 [PANEL_HTTPS.md](PANEL_HTTPS.md)。

## 修复的问题

`v2.19.0` 的标签流水线曾全绿并成功发布。随后归档发布证据的文档提交
`87b47bac03570df4cd02ce06bb8570a0f11b360a` 在 `main` 触发的
[Test 52675071713](https://github.com/LegspCpd/lc/actions/runs/52675071713)
中，Dashboard 与 Linux amd64 测试通过，竞态/格式作业却失败：既有
`TestProbeHandshakeCancellationAcrossCarriers/ws-utls` 在 300 ms 截止后得到
`lc: read upgrade response: read tcp …: i/o timeout`，而公开探针契约要求
`errors.Is(err, context.DeadlineExceeded)`。该次失败已保留在公开历史，没有
将文档提交记作全绿，也没有移动已经验证并发布的 `v2.19.0` 标签。

根因是同一截止时刻的两个通知源存在很窄的先后差：升级握手给底层 socket
设置了由调用方 deadline 得到的期限，socket 定时器可能先返回
`os.ErrDeadlineExceeded`，此时 Go 的 context 定时器回调尚未写入 `ctx.Err()`。
连接确实已被取消，但错误被当成普通网络超时返回，调用方不能可靠地按 context
截止分类。这影响错误身份，不是握手继续挂起或身份认证失效。

## 修复内容

提交 `9b7675a`（`fix(lc): classify expired dial socket deadlines as context
errors`）在 `internal/lc/client.go` 的 `dialContextError` 中增加窄化处理：

- 先保留已有优先级：客户端已关闭返回 `net.ErrClosed`，`ctx.Err()` 非空则返回
  该 context 错误。
- 只当调用方自己的 deadline 已到，且底层错误经 `errors.As` 确认实现
  `net.Error` 且 `Timeout()` 为真，才归一为 `context.DeadlineExceeded`。
- 早于调用方截止的独立网络超时仍保留原错误；非超时故障也不改写成 context
  截止。没有放宽探针测试的 `errors.Is` 断言。

新增 `internal/lc/client_context_test.go` 的三个确定性单测：模拟“墙钟期限已过、
但 `ctx.Err()` 仍为空”的瞬时窗口，核对了正常归一、提前独立超时不被误标、非超时
错误不被误标。测试不依赖睡眠碰运气。本地只执行了 `gofmt`、`git diff --check`
等静态检查；编译、测试与运行证据均来自 GitHub Actions。

## 标签前验证

修复提交已在 GitHub 托管 runner 上通过：

- [Test 52675807405](https://github.com/LegspCpd/lc/actions/runs/52675807405)
  **3/3 成功**：作业 `163017699001` Dashboard typecheck/Vite、`163017849341`
  Linux amd64 单元/环回测试、`163017849377` Race detector 与格式/shell/浏览器
  测试语法检查。
- [Build 52675807353](https://github.com/LegspCpd/lc/actions/runs/52675807353)
  **18/18 成功**：仪表盘、13 个 Linux 目标及 4 个 Android 交叉编译目标，无跳过。
- [Acceptance and Release 52675971543](https://github.com/LegspCpd/lc/actions/runs/52675971543)
  **3 个适用作业全部成功**：`163018240392` 测试产物核验/暂存、
  `163018788014` rootless 普通用户安装与真实 Chromium、`163018788122` 默认
  systemd 安装与真实 Chromium；三个仅标签发布/公开资产复验作业因本次是
  `main` 推送按设计跳过。

这次成功证明修复在已执行的托管回归中通过，不把一次成功夸大为所有调度条件下
永不重现的证明。实际验证仍限于 Linux 托管回环、Chromium 与 Android 静态交叉
编译，不含真实公网吞吐、可信证书签发/续期、Android 真机或第三方安全审计；
长期路线图的未实现项仍以 [LC_VNEXT.md](LC_VNEXT.md) 为准。
