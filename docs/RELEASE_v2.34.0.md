# lc v2.34.0 — 生命周期 Webhook 的重试取消与显式入队结果

发布日期：2026-12-31。

本版修补可选外发生命周期 Webhook 的 Go 调度器。将消息放入队列与检查当前
目标/签名配置在同一互斥区间内完成；目标、签名密钥或启用状态改变时，使用旧
配置的排队项目、等待退避的项目和正在发送的请求都会被取消，尚未结束的旧任务
各计入一次 `dropped`。等待退避的旧项目在取消后用同一个已取消上下文中止，
不继续尝试，不换用其他密钥或目标重发。取消优先于把旧调用返回的 `HTTP N`、
网络错误或迟到成功写入新配置的 `delivered`、`failed` 或 `last_error`。

已在途的旧 HTTP 请求也会收到取消信号，但取消不是远端拒收或撤回协议。接收端
仍可能先收到并处理旧请求；旧请求若在配置提交前已经完成并计数，该结果不撤回。
实际向接收端发送的字节、签名覆盖范围、重试次数、目标公网地址白名单、TLS、
超时、非阻塞入队或 API 不回退；从 `v2.33.0` 或更早版本升级不会自动发送或
停止任何已配置目标。

## Go 调用接口及兼容

- `(*notify.Dispatcher).TryEmit(eventType string, data map[string]string) (string, error)`
  返回已入队事件生成的 `evt_…` ID。队列满时返回错误 `queue_full` 并计入
  `dropped`；禁用或未配置时返回 `disabled`；已关闭时返回 `dispatcher_closed`
  （Go 常量名为 `DeliveryQueueFull`、`DeliveryDisabled`、`DeliveryClosed`）。
  这三种入队错误不触发远程尝试。`Emit` 保持原先签名，委托同一尝试路径，仅在
  成功入队时返回 `true`。
- 没有修改 `Status` 的结构或字段集合（`dropped` 的计数范围见上），没有新增持久化设置、HTTP 路由、Web UI、
  通知类型、遥测或服务端功能。不把成功入队当成接收端 `2xx` 的回执。本次增量
  不引入跨重启发件箱、自动重放保护、任意新目的地校验豁免、可靠消息总线或
  HMAC 密钥托管。
- 原有可取消的 TLS/HTTP 调用边界不变。拒绝重定向、不回传完整目标 URL 或响应
  正文仍然适用。单个队列 64 项、单个顺序工作者、进程内累计计数不变。

## 回归与托管证据

本机只作 `gofmt` 和 `git diff --check` 静态检查。测试和交叉构建由 GitHub
Actions 执行；编译成功不代表每种平台或移动设备都做过真机运行。

[Release v2.34.0](https://github.com/LegspCpd/lc/releases/tag/v2.34.0) 于
`2026-12-30T19:18:23Z` 发布（发布元数据 `id=504405731`），非草稿、非预发布。
annotated tag `v2.34.0` 的对象为 `64ff726ba4d8168e279f652cf149014e5480bdb0`，
指向最终实现提交 `db0b77bca71d887495b09a515fb0fc20c937f907`（`db0b77b`）。
该提交修正了首次托管失败暴露的队列满测试同步问题；失败的旧测试预期不计入
本版发布证据，最终实现、标签与公开资产均以 `db0b77b` 为准。

| 流水线 | GitHub Actions API 实际结果 |
| --- | --- |
| [候选 main Test 52820223103](https://github.com/LegspCpd/lc/actions/runs/52820223103) | 成功，3/3，`19:10:44Z` 更新。 |
| [候选 main Build 52820223230](https://github.com/LegspCpd/lc/actions/runs/52820223230) | 成功，18/18，`19:09:59Z` 更新。 |
| [候选非标签 Acceptance 52820417245](https://github.com/LegspCpd/lc/actions/runs/52820417245) | 成功；暂存核对 `19:10:10Z–19:11:30Z`，默认安装真实 Chromium `19:11:32Z–19:12:52Z`，rootless 用户安装真实 Chromium `19:11:32Z–19:13:13Z`；三项发布/公开下载作业按非标签预期跳过，整段 `19:13:14Z` 更新。 |
| [正式 tag Test 52820751280](https://github.com/LegspCpd/lc/actions/runs/52820751280) | 成功，3/3，`19:14:33Z` 更新。 |
| [正式 tag Build 52820751462](https://github.com/LegspCpd/lc/actions/runs/52820751462) | 成功，18/18，`19:13:09Z` 更新。 |
| [正式 Acceptance and Release 52820965746](https://github.com/LegspCpd/lc/actions/runs/52820965746) | 成功，6/6，`19:18:56Z` 更新。 |

18 个构建目标为 Dashboard、13 个 Linux 和 4 个 Android Go 目标。托管 Test
检查 Webhook 取消与轮换回归、既有通知/探针/环回测试、race、格式化、shell
和浏览器测试语法。两档真实 Chromium 验收继续验证既有面板与安装路径；
本版不新增浏览器交互步骤。

| 正式运行作业 | 完成区间（UTC）与结果 |
| --- | --- |
| Verify tests and stage artifacts | `19:13:19Z–19:15:13Z`，成功。 |
| Default install + real Chromium acceptance | `19:15:15Z–19:16:40Z`，成功。 |
| Rootless user install + real Chromium acceptance | `19:15:15Z–19:17:38Z`，成功。 |
| Publish tagged release assets | `19:17:44Z–19:18:25Z`，成功。 |
| Download published Linux release and smoke-test rootless install | `19:18:27Z–19:18:39Z`，成功。 |
| Download published Linux release and smoke-test install | `19:18:27Z–19:18:55Z`，成功。 |

发布后的两个 Linux 冒烟分别从公开 Release 下载并验证默认与 rootless 路径。
这里的 rootless 是普通用户安装验证，不是提权或权限绕过。

### 公开资产核验

[Release API](https://api.github.com/repos/LegspCpd/lc/releases/tags/v2.34.0)
列出 **36 个资产**，均 `uploaded`，合计 **266,433,756 字节**：17 个
Linux/Android `.tar.gz` 及 17 个对应的独立 `.sha256`，加 `install.sh`
`7,862` 字节和 `SHA256SUMS` `1,506` 字节。归档最小为
`lc-linux-mips64le.tar.gz`（`14,777,532` 字节），最大为
`lc-android-386.tar.gz`（`16,629,247` 字节）。

另行实际下载全部 36 个公开文件到仓库外临时目录，按各自下载的字节复算
SHA-256 并逐文件对照 API 的 `digest`、复核大小；再按下载的 `SHA256SUMS`
核对 17 个归档，并逐个执行 17 个独立 `.sha256` 文件。结果为 API **36/36
一致**、合并清单 **17/17 一致**、独立校验文件 **17/17 一致**，文件总字节数
也与 API 相符。

- `SHA256SUMS`：
  `ad8633cca082e976582a066cd648eeb544a1f18856d90df47e968cf2d9f1e490`
- `install.sh`：
  `55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`
- `lc-linux-amd64.tar.gz`：
  `381e305f597a024315745692101044448e4545c92d9a9a94967346db46942eaa`

本次是下载摘要与大小复核，非安装脚本的独立本机执行、第三方安全审计或
长期防篡改存储证明。临时下载目录与其中 36 个文件已清理，标签和发布资产未改。

## 文档回填提交的托管回归

托管证据回填提交 `7af4e01d8da7d436f1dac99fb4a41a02b163f4a3`（`7af4e01`）
已推送并核验对应的托管结果：

- [Test 52822928547](https://github.com/LegspCpd/lc/actions/runs/52822928547)：
  3/3 成功，`19:26:26Z` 更新。
- [Build 52822928529](https://github.com/LegspCpd/lc/actions/runs/52822928529)：
  18/18 成功，`19:26:15Z` 更新。
- [非标签 Acceptance 52823226736](https://github.com/LegspCpd/lc/actions/runs/52823226736)：
  成功；暂存核对 `19:26:24Z–19:27:09Z`，默认安装真实 Chromium
  `19:27:11Z–19:28:40Z`，rootless 用户安装真实 Chromium
  `19:27:11Z–19:28:31Z`；三项发布/公开下载作业按预期跳过，整段
  `19:28:41Z` 更新。发布资产未随文档回填重新生成。

本段是仅修改发布说明的追加提交；实现、标签、公开资产和上述托管记录均未
改变。发布资产以 `db0b77b` 对应的正式标签流水线为准，最终工作区 HEAD
以其后仅文档提交的托管回归为准。
