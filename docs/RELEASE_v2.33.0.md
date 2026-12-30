# lc v2.33.0 — 探针报告的可选手工延迟排序

发布日期：2026-12-31。

本版给实验性 `lc probe` 增加默认关闭的 `-rank` 报告排序。它只对**本次**
探测已得到的结果做稳定排序，为运维人员调整优先级提供当次参考，不改变
测量方法、探测顺序、超时、退出码、fleet 配置、运行中路由或服务端。

## 命令与排序口径

```sh
# 单轮：成功节点按包含握手与控制往返的 latency_ms 升序
lc probe -config fleet.json -rank

# 多轮：成功节点按取整后样本的 rtt_median_ms 升序，并输出稳定 JSON
lc probe -config fleet.json -samples 5 -rank -json
```

- 不指定 `-rank` 时行为与报告形状不变，节点仍按配置顺序输出；多轮仍只
  追加 `samples`、`rtt_ms`、`rtt_min_ms`、`rtt_median_ms`、`rtt_max_ms`。
- 指定 `-rank` 时，成功节点排在所有失败节点之前。`-samples 1` 按
  `latency_ms` 升序；`-samples N`（`N > 1`）只按 `rtt_median_ms` 升序。
  多轮排序不把 `latency_ms` 用作同分决胜，也不计算新的加权分数。
- 同分的成功节点保留原配置相对顺序；失败节点彼此也保留原配置相对顺序。
  只重排报告，不修改延迟值、样本、错误文本、传输名或节点名。
- 人类可读输出只改变行的顺序，行格式不变。JSON 的 `format` 仍为
  `lc.probe.v1`；只有显式指定 `-rank` 才在顶层追加 `ranked_by`，值为
  `"latency_ms"` 或 `"rtt_median_ms"`，不增加每节点名次字段。
- 成功、失败、超时与中断的定义不变。任一节点失败仍先输出完整报告，再以
  非零退出；失败节点只是被排在成功节点之后，并不会被省略或伪装成可用。

`-rank` 是一次诊断的人工排序辅助。`latency_ms` 包含外层建立、握手与首轮
控制回复；多轮中位数只概括控制面样本，忽略离散度、历史失败和容量。
所以排名第一不保证吞吐、丢包、数据面或长期质量最优，不构成自动选路、
健康阈值、SLA 或节点容量证明。工具不写回 `fleet.json`，不切换运行中
fleet 的 `priority` / `round-robin` 策略或冷却状态，也不迁移连接。多轮
排名仍受 `-timeout` 的每节点总预算、会话上限和临时探针限制；详见
[PROBE.md](PROBE.md) 与 [FLEET.md](FLEET.md)。

## 实现、兼容与测试

- [探针命令行](../cmd/lc/probe.go)：`rankProbeResults` 使用稳定排序；
  仅 `runProbe` 收集全部结果后调用，未指定 `-rank` 时完全不进入排序。
  参数、采样、网络和输出错误路径沿用 v2.32.0，不修改 Go `ProbeControl`
  或客户端/服务端协议。
- [命令行测试](../cmd/lc/probe_test.go)：新增单轮延迟排序、失败置后与
  稳定同分；多轮中位数优先于建立耗时、同分保留配置顺序；排序不改写数据；
  `ranked_by` 仅显式排序后出现；JSON 首项及人类可读行顺序同步变化。
- 文档同步 README、PROBE、FLEET 和路线图；本版不改 WebUI、依赖、构建
  矩阵、安装脚本、协议帧或配置 schema。

## 自动化验证与正式发布

最终实现提交 `0565fcc42c9ca219458338019d569e31f6adc45a`（`0565fcc`）已上传
`main` 并通过以下候选与正式标签检查。本机仅执行 `gofmt`、`git diff --check`
和静态审阅，不执行 Go/npm 真构建或单元测试；编译成功亦不代表每种平台或
移动设备都做过真机运行。

[Release v2.33.0](https://github.com/LegspCpd/lc/releases/tag/v2.33.0) 于
`2026-12-30T18:07:55Z` 发布（发布元数据 `id=504329171`），非草稿、非预发布。
annotated tag `v2.33.0` 的对象为 `8fab765cdb8820f55440d3616a814aaaf4670ef8`，
指向最终实现提交。

| 流水线 | GitHub Actions API 实际结果 |
| --- | --- |
| [候选 main Test 52807881198](https://github.com/LegspCpd/lc/actions/runs/52807881198) | 成功，3/3，`18:00:14Z` 更新；`cmd/lc` 单元作业已完成并通过。 |
| [候选 main Build 52807881186](https://github.com/LegspCpd/lc/actions/runs/52807881186) | 成功，18/18，`17:59:49Z` 更新。 |
| [候选非标签 Acceptance 52808120158](https://github.com/LegspCpd/lc/actions/runs/52808120158) | 成功；暂存核对 `17:59:56Z–18:00:51Z`，rootless 用户安装真实 Chromium `18:00:53Z–18:02:16Z`，默认安装真实 Chromium `18:00:53Z–18:02:13Z`；三项发布/公开下载作业按非标签预期跳过。 |
| [正式 tag Test 52808700688](https://github.com/LegspCpd/lc/actions/runs/52808700688) | 成功，3/3，`18:04:47Z` 更新。 |
| [正式 tag Build 52808700693](https://github.com/LegspCpd/lc/actions/runs/52808700693) | 成功，18/18，`18:04:11Z` 更新。 |
| [正式 Acceptance and Release 52808914641](https://github.com/LegspCpd/lc/actions/runs/52808914641) | 成功，6/6，`18:08:23Z` 更新。 |

18 个构建目标仍为 Dashboard、13 个 Linux 和 4 个 Android Go 目标。托管
Test 完成既有真实回环探针及新增排序回归，并检查 race、格式化、shell 和
浏览器测试语法。两档真实 Chromium 验收继续验证既有面板与安装路径；
本版不新增浏览器交互步骤。

| 正式运行作业 | 完成区间（UTC）与结果 |
| --- | --- |
| Verify tests and stage artifacts | `18:04:21Z–18:05:29Z`，成功。 |
| Default install + real Chromium acceptance | `18:05:30Z–18:06:43Z`，成功。 |
| Rootless user install + real Chromium acceptance | `18:05:31Z–18:06:52Z`，成功。 |
| Publish tagged release assets | `18:07:00Z–18:07:58Z`，成功。 |
| Download published Linux release and smoke-test rootless install | `18:08:00Z–18:08:07Z`，成功。 |
| Download published Linux release and smoke-test install | `18:08:00Z–18:08:22Z`，成功。 |

发布后的两个 Linux 冒烟分别从公开 Release 下载并验证默认与 rootless 路径。
这里的 rootless 是普通用户安装验证，不是提权或权限绕过。

### 公开资产核验

[Release API](https://api.github.com/repos/LegspCpd/lc/releases/tags/v2.33.0)
列出 **36 个资产**，均 `uploaded`，合计 **266,322,722 字节**：17 个
Linux/Android `.tar.gz` 及 17 个对应的独立 `.sha256`，加 `install.sh`
`7,862` 字节和 `SHA256SUMS` `1,506` 字节。归档最小为
`lc-linux-mips64le.tar.gz`（`14,772,663` 字节），最大为
`lc-android-386.tar.gz`（`16,622,095` 字节）。

另行实际下载全部 36 个公开文件到仓库外临时目录，按各自下载的字节复算
SHA-256 并逐文件对照 API 的 `digest`、复核大小；再按下载的 `SHA256SUMS`
逐项核对 17 个归档。结果为 API **36/36 一致**、合并清单 **17/17 一致**，
文件总字节数也与 API 相符。

- `SHA256SUMS`：
  `ed68890a3c8af45d4447b7560c25be8e089bf211763378538af8194919480da4`
- `install.sh`：
  `55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`
- `lc-linux-amd64.tar.gz`：
  `bbac4a038d6d9c3424556417f96cfdfe7f304eccb41acf0bbe6c4315ed856969`

本次是下载摘要与大小复核，非安装脚本的独立本机执行、第三方安全审计或
长期防篡改存储证明。临时下载目录与其中 36 个文件已清理，标签和发布资产未改。

## 最终文档提交的托管回归

最终文档提交 `a349dffd3f6b78e8eee25244c3a190ae71f02187`（`a349dff`）已推送
并核验对应的托管结果：

- [Test 52810358481](https://github.com/LegspCpd/lc/actions/runs/52810358481)：
  3/3 成功，`18:14:32Z` 更新。
- [Build 52810358505](https://github.com/LegspCpd/lc/actions/runs/52810358505)：
  18/18 成功，`18:13:33Z` 更新。
- [非标签 Acceptance 52810574894](https://github.com/LegspCpd/lc/actions/runs/52810574894)：
  成功；暂存核对 `18:13:41Z–18:15:03Z`，默认安装真实 Chromium
  `18:15:05Z–18:16:41Z`，rootless 用户安装真实 Chromium
  `18:15:05Z–18:16:56Z`；三个发布/公开下载作业按预期跳过，整段
  `18:16:56Z` 更新。发布资产未随文档回填重新生成。

至此，本版实现、正式标签的公开交付与最终文档回归均已完成。
