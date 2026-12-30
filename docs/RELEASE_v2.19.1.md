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

## 正式标签与公开产物

补丁说明提交 `1a93f315726e3526975b7d9037cfbe34c607d736`（`docs(lc): document
v2.19.1 cancellation error classification fix`）在 `main` 上也通过：
[Test 52676614342](https://github.com/LegspCpd/lc/actions/runs/52676614342) 3/3、
[Build 52676614414](https://github.com/LegspCpd/lc/actions/runs/52676614414)
18/18、[Acceptance 52676846815](https://github.com/LegspCpd/lc/actions/runs/52676846815)
的产物核验和默认/rootless 真实 Chromium 两档均成功，三个仅标签发布作业按
事件跳过。随后在该提交上创建并推送带说明的 `v2.19.1` 标签：标签对象
`54719f4abf2c6d128f16e4e12fc551d95da75367`，peeled commit `1a93f31…`。

正式标签与补丁代码上实际通过的托管流水线：

- **Test**
  [52677184382](https://github.com/LegspCpd/lc/actions/runs/52677184382)
  **3/3 成功**：`163022255488` Dashboard typecheck/Vite、`163022363548`
  Linux amd64 单元与环回测试、`163022363607` Race detector、格式、shell 和
  浏览器测试语法检查。
- **Build**
  [52677184474](https://github.com/LegspCpd/lc/actions/runs/52677184474)
  **18/18 成功**：仪表盘、13 个 Linux 构建及 4 个静态 Android ABI 交叉编译，
  无跳过。Android 产物没有在本轮安装到真机。
- **Acceptance and Release**
  [52677347244](https://github.com/LegspCpd/lc/actions/runs/52677347244)
  **6/6 全部成功**：`163022797295` 测试/暂存产物核验；
  `163023328798` rootless 普通用户安装与真实 Chromium；`163023328903` 默认
  systemd 安装与真实 Chromium；`163023854077` 发布正式资产；
  `163024157609` 从公开 GitHub Release 下载并验证默认 systemd 安装；
  `163024157645` 从同一公开 Release 下载并验证 rootless 安装。两档浏览器各
  实际报告 `2 passed`（默认 **25.8s**，rootless **29.7s**），三个 Playwright
  场景用时不是吞吐或抗探测指标。
- 发布与下载作业的最终日志分别记录 `Verified published v2.19.1: pinned
  binaries, first install, systemd startup, loopback auth boundary, health,
  idempotent redeploy and public-release self-update.` 和 `Verified published
  v2.19.1 without root: public download, checksum, rootless startup,
  profile/version health, auth boundary and cleanup.`。

GitHub API 的 `releases/latest` 确认
[v2.19.1](https://github.com/LegspCpd/lc/releases/tag/v2.19.1) 为当前最新正式版：
Release id `503413891`，`draft=false`、`prerelease=false`，发布时间
`2026-12-30T04:17:47Z`（Asia/Shanghai 12:17:47），**36** 个资产合计
**262191776 字节**：17 个 Linux/Android 归档、17 个独立 `.sha256`、校验清单和
安装脚本。匿名 HTTPS 下载到隔离目录后核对：

| 公开文件 | 字节数 | SHA-256 |
| --- | ---: | --- |
| `SHA256SUMS` | 1506 | `1ef4a8b08d32f8c8a681b161a054939f00c9bf23384903e4e1062af21f5f8ac3` |
| `lc-linux-amd64.tar.gz` | 16103833 | `5418cfa095fea27f450f3fa91e6658330a88076e8c7ec7b7973f43ed8fbd2a71` |
| `install.sh` | 7862 | `55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332` |

三者的尺寸和摘要均与 GitHub API 的资产元数据一致；`SHA256SUMS` 的 17 行逐项
与 API 摘要比对为 17/17 匹配，独立运行 `sha256sum -c` 验证下载的 amd64 归档为
`OK`。归档目录列表为 30 个条目，含 `docs/PANEL_HTTPS.md`、
`docs/RELEASE_v2.19.1.md` 与 `docs/RELEASE_v2.19.0.md`，即补丁归档包含本说明
的标签前部分和功能基线说明。主机只下载、哈希并列出归档，没有在本机执行其中
的 Linux/Android 二进制；实际执行证据均来自上述托管 runner。
