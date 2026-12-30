# lc v2.15.0 — 实验性多节点入口的可选冷却恢复探测

`v2.15.0` 是继 `v2.14.0` 之后的实验性增量。它保留 LC-1 线协议、bundle、
传输、面板、配额与限速行为，只增强独立的 `lc fleet -config fleet.json`
命令：允许管理员显式开启后台恢复探测，让因 LC 会话获取失败而冷却的节点在
冷却到期后被主动重试。默认仍然关闭；它不引入外部测速、订阅、TUN 或会话
热迁移，也不能据此声称已实现 LC-REALITY、ECH、后量子迁移、原生 Brutal
带宽补偿或完整的公网自动故障转移。

## 新能力

- **可选且默认关闭的配置**：`fleet.json` 新增可选整数
  `recovery_probe_seconds`。省略或 `0` 表示关闭，正整数允许 `1..3600`，
  负数、超过 `3600` 或非整数在加载时拒绝。仍是严格 JSON，未知字段继续被
  拒绝。旧 `fleet.json` 无需修改即可升级；但旧版 `lc` 不认识这个新字段，
  若要让新版文件生效，需要两端都使用能读取该字段的新版二进制。
- **只重试冷却中的启用节点**：开启后，在 `lc fleet` 实际运行
  `Fleet.Serve` 时启动一个进程内定时器，每隔设定间隔检查节点状态。只有
  已启用、确实因会话获取失败而冷却、且原 `cooldown_seconds` 已到期的节点
  才会执行主动重试。健康的、从未失败的、轮转中暂未使用的以及 `disabled`
  节点不会被后台触碰；禁用节点仍不读取配置、不启动子客户端、不参与冷却或
  恢复判断。
- **复用原有会话获取**：主动恢复调用节点原有的 `probe`，即尝试取得或复用
  该独立子客户端的 LC 会话；它可能执行外层连接、证书校验与 LC-1 握手，
  并不是 HTTP、DNS、ICMP 或延迟探测，也没有可配置的探测目标。成功只说明
  该节点能取得 LC 会话，不保证特定网站、目标端口、UDP 关联或真实线路质量。
- **明确的成功、失败与并发语义**：重试成功后清除冷却截止时间和最近错误，
  节点回到正常的优先级或轮转选择；累计 `Failures` 保留作为诊断。仍未成功
  则增加 `Failures`、更新最近错误，并从这次失败重新计算完整的
  `cooldown_seconds`。新连接与后台恢复对同一节点共用原有的串行化探测锁；
  若按需选择已先恢复节点，后台会重新检查状态而不会重复探测。
- **有界的生命周期与遗留限制**：间隔是检查机会，不保证恰好在冷却结束的
  那一刻探测；实际重试受 tick 相位与串行探测影响。取消 `Serve` 的上下文
  或关闭入口后不再安排后续 tick；已进入底层会话获取的一次调用不被承诺中途
  中断。冷却、错误与计数仅保存在进程内存，重启归零。已建立连接仍不迁移、
  不重放；没有独立的总切换超时、面板配置页、CLI 状态 API、真实节点延迟
  测量或可用性 SLA。

完整字段、配置示例与故障边界见 [FLEET.md](FLEET.md)。该清单中标为未实现
的 REALITY、ECH、后量子迁移、原生 UDP、外部订阅与地区测量等并未随本版
交付，见 [LC_VNEXT.md](LC_VNEXT.md)。

## 验证范围

实现与行为文档提交为 `c4f1a163daf5af534889b2dcfd99e4528f68a2cc`，在
`main` push 上的托管结果：

- [Test 52644753550](https://github.com/LegspCpd/lc/actions/runs/52644753550)
  **3/3 成功**：Dashboard 类型检查与 Vite 构建、Linux amd64 单元/回环集成
  与 vet，以及包含新用例的竞态检测、格式、脚本和浏览器测试语法检查。
- [Build 52644753776](https://github.com/LegspCpd/lc/actions/runs/52644753776)
  **18/18 成功**：Web 构建、13 个 Linux 目标及 4 个 Android ABI；Android
  仍只交叉编译与静态校验，没有真机运行声明。
- [Acceptance and Release 52644964796](https://github.com/LegspCpd/lc/actions/runs/52644964796)
  attempt 2 **成功**。首次尝试中暂存作业与无 root 的真实 Chromium 验收
  通过（浏览器场景 24.8 秒）；默认作业因该 runner 自带的
  `outbound-proxy` 已监听 `127.0.0.2:443`，导致 `lcd` 绑定 `:443` 报
  `address already in use`，安装健康检查失败，并非新的恢复探测断言失败。
  只重跑失败的默认作业后，在不传端口、服务或账号覆盖的情况下，默认归档
  安装、实际面板场景及卸载清理于 23.1 秒通过。`main` push 的发布与公开
  下载冒烟按设计跳过；正式标签结果随后归档在
  [DEPLOYMENT_SMOKE.md](DEPLOYMENT_SMOKE.md#v2150)。

文档与基线提交 `74b79f1622c37e054bd649bfe28c398dbf7c8a78` 在 `main` 上
也首轮通过：[Test 52646491833](https://github.com/LegspCpd/lc/actions/runs/52646491833)
3/3、[Build 52646491969](https://github.com/LegspCpd/lc/actions/runs/52646491969)
18/18、[Acceptance 52646671453](https://github.com/LegspCpd/lc/actions/runs/52646671453)
含两档真实 Chromium 验收通过（默认 26.3 秒，无 root 24.5 秒）。

首次给该提交打标签时，更重负载下的
[Test 52647212200](https://github.com/LegspCpd/lc/actions/runs/52647212200)
竞态作业报告 `TestFleetServeActivelyRecoversCoolingNode` 失败：该计时用例把
`Cooling=false` 误当作主动恢复已发生的证据，但测试设置的 10 毫秒冷却在
调度到达前已经自然到期，原子探测计数仍为初始失败的 1 次。它不表示数据竞态
或产品限流/冷却实现失效。该标签试验没有发布资产，已撤下。修复提交
`7517f2ea5d0bfef58b9fcd2c36ad182f023eb0dd` 只调整测试，要求实际成功探测计数
达到 2 且恢复状态已清空后才通过；产品代码不变。修复后的
[Test 52647873407](https://github.com/LegspCpd/lc/actions/runs/52647873407)
3/3（包含竞态检测）、[Build 52647873433](https://github.com/LegspCpd/lc/actions/runs/52647873433)
18/18、
[Acceptance 52648061111](https://github.com/LegspCpd/lc/actions/runs/52648061111)
两档真实 Chromium 验收（默认 22.7 秒，无 root 28.9 秒）均在 attempt 1 成功。
正式发布以修复后并重新验证的标签为准。

最终文档提交 `fc2dfd2c11b491177a53400258f521f83adb383d` 在 `main` 上由
[Test 52648601990](https://github.com/LegspCpd/lc/actions/runs/52648601990)
3/3、[Build 52648601920](https://github.com/LegspCpd/lc/actions/runs/52648601920)
18/18 和 [Acceptance 52648793968](https://github.com/LegspCpd/lc/actions/runs/52648793968)
attempt 1 两档真实 Chromium（默认 23.2 秒，无 root 24.7 秒）验证。重新创建的
带说明标签对象 `d1d02baf4140444ab94705c696130007cde9ccf4` 指向该提交；其
[Test 52649306276](https://github.com/LegspCpd/lc/actions/runs/52649306276)
**3/3**、[Build 52649306271](https://github.com/LegspCpd/lc/actions/runs/52649306271)
**18/18**、[Acceptance and Release 52649502732](https://github.com/LegspCpd/lc/actions/runs/52649502732)
attempt 1 **6/6** 全绿，含两档实际 Chromium（默认 23.3 秒，无 root 26.8 秒）、
36 个公开资产的发布以及从真实 Release 下载的两档安装/卸载冒烟。
[v2.15.0](https://github.com/LegspCpd/lc/releases/tag/v2.15.0) 已于
`2026-12-30T00:55:25Z` 公开，为 latest、非 draft、非 prerelease；实际下载哈希、
归档内容与安装日志证据见
[DEPLOYMENT_SMOKE.md](DEPLOYMENT_SMOKE.md#v2150)。

新增 Go 测试覆盖配置默认值、显式正整数的归一化、负数与超上限拒绝；用可注入
时钟验证冷却未到期不重试、到期成功恢复、只处理冷却节点、失败重新起完整
冷却、按需选择抢先恢复时不重复后台探测，以及累计失败计数语义。另有通过
实际 `Fleet.Serve` 运行 ticker 的并发安全用例，以原子计数确认初始失败后
后台成功恢复、健康后不再反复探测，并验证取消退出。现有真实
TLS/HTTP2 环回故障转移集成用例继续通过。没有新增公网节点、真实断网恢复、
第三方互操作或性能测量证据；计时用例中的毫秒级间隔只用于确定性验证。

## 升级与限制

这是可直接替换二进制并沿用既有 `fleet.json` 的增量；只有主动加入正整数
`recovery_probe_seconds` 才启用后台调度。公开 Linux/Android 归档、摘要与
安装方式保持不变，版本以正式 Release 资产为准。本机没有执行任何构建或
发布二进制，实际运行证据均来自 GitHub Actions 的临时 Ubuntu 24.04 amd64
runner 与真实 Chromium。该增量仍属实验性本地多节点入口，不构成第三方
安全审计、抗审查有效性、跨地区可用性或生产级 SLA 证明。
