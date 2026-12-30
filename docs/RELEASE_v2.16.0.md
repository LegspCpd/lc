# lc v2.16.0：离线流量元数据报告（实验性诊断）

`v2.16.0` 在统一 `lc` 命令中增加 `lc traffic-report`。它只读 classic pcap，
把已捕获的 IPv4/IPv6 TCP、UDP 单向流汇总成终端或 JSON 报告，为后续整形实验
提供可重复的包长和到达间隔描述口径。此版本**没有**实现 LC-REALITY、抓包器、
自动调参、浏览器流量模型、抗探测测量结论或新的传输/安全保证。

## 使用与实现

```sh
lc traffic-report -pcap capture.pcap
lc traffic-report -pcap capture.pcap -json > report.json
lc traffic-report -pcap capture.pcap -max-packets 100000 -max-flows 4096
```

新命令入口在 `cmd/lc/main.go`，解析/统计在 `internal/lc/pcap.go`，文本渲染在
`internal/lc/pcap_format.go`，合成夹具测试在 `internal/lc/pcap_test.go`。
完整输入、字段、资源上限与隐私口径见 [TRAFFIC_REPORT.md](TRAFFIC_REPORT.md)。

- classic pcap 微秒/纳秒、小端/大端均支持；pcapng 明确拒绝，不依赖 libpcap。
- 输入链路：Ethernet（含最多两层常见 VLAN 标签）、SLL/SLL2、BSD null/loop、
  raw IP。分析 TCP/UDP，记录单向端口对；跳过非 IP、非 TCP/UDP、IP 分片和
  被 snaplen 截断的记录，其余头部不一致计入忽略或报错。
- 输出线上原始字节、IP/TCP/UDP 头之外的有效载荷字节、包长分布、同方向到达
  间隔、乱序数和全局时间跨度；JSON schema 为 `lc-traffic-report/v1`。
- 默认上限 1,000,000 包/65,536 流，可调硬上限 10,000,000/262,144；超过即
  报错，不输出部分结果。每包 captured length 上限 1 MiB；不保留包内容。
- 离线只读，不建立网络连接、不生成流量、不修改发送策略/配置/线协议；报告
  只描述捕获点观测，不能证明抗检测、防封锁、匿名性或性能提升。

## 托管验证

所有 Go 编译/测试由 GitHub Actions 执行。开发期间托管测试先暴露了测试夹具的
作用域和字节序错误，未据此发布：

1. `96fd594`（功能与使用文档）的 [Test 52653432262](https://github.com/LegspCpd/lc/actions/runs/52653432262)
   在 `go vet` 阶段发现测试夹具 `otherFrame`/`missingData` 变量作用域不匹配；
   `62f38cf` 只移动 `otherFrame`，`c513538` 继续将两个夹具放到消费它们的
   测试函数。后一运行的 [Test 52654117437](https://github.com/LegspCpd/lc/actions/runs/52654117437)
   编译通过，但混合流测试的合成 IPv6 地址字节位置写错，big-endian DLT_NULL
   夹具的地址族字节序与合成 pcap 头不一致，普通及竞态测试均在断言处失败。
2. `be6dd33` 只修正测试夹具：按网络字节序构造 `2001:db8::1/2`，并让 null
   loopback 的地址族与其合成捕获的主机字节序一致。产品解析代码自 `96fd594`
   起未因这些失败而改动。该提交的 [Test 52654510452](https://github.com/LegspCpd/lc/actions/runs/52654510452)
   首轮 **3/3 成功**：Dashboard 类型检查/Vite、Linux amd64 单元/回环测试、
   竞态/格式/shell/浏览器脚本语法检查；新增离线解析测试在普通与 `-race`
   模式均通过（日志 `.tmp/v216-unit-pass.log`、`.tmp/v216-race-pass.log`）。
   [Build 52654510397](https://github.com/LegspCpd/lc/actions/runs/52654510397)
   首轮 **18/18 成功**（Dashboard 与 Linux/Android 全部目标）。
3. [Acceptance and Release 52654655064](https://github.com/LegspCpd/lc/actions/runs/52654655064)
   首轮 rootless 安装+真实 Chromium `1 passed (23.7s)`；默认安装尚未进入浏览器
   测试，就在托管 runner 的 `:443` 绑定阶段失败，systemd 日志为
   `listen tcp :443: bind: address already in use`，监听快照显示 runner
   注入的 `127.0.0.2:443 outbound-proxy`。未把环境端口冲突归因为本功能错误；
   重跑失败作业，attempt 2 **成功**，默认档真实 Chromium `1 passed (24.2s)`。
   main 推送不发布/不冒烟已有公开版本，这两类作业在该验收运行中按设计跳过。
   重跑证据 `.tmp/v216-accept-rerun-default.log`、`.tmp/v216-accept-rerun-rootless.log`；
   首轮失败日志 `.tmp/v216-accept-default-fail.log`。

验收的自动化范围是合成捕获夹具与既有真实安装/浏览器回归，**没有**在 CI 中
执行真实浏览器抓包、真实网络 DDoS/抗探测评估或 Android 真机运行；Android
只验证交叉编译。

## 最终基线、标签与公开资产

包含使用文档与首版发布说明的 `b89f8eb` 是打标基线，独立复验全部通过：

- [Test 52655718410](https://github.com/LegspCpd/lc/actions/runs/52655718410)
  的 Dashboard、Linux 单元/回环、竞态/格式/脚本检查 **3/3 成功**；
  [Build 52655718467](https://github.com/LegspCpd/lc/actions/runs/52655718467)
  **18/18 成功**（Dashboard、13 个 Linux 目标和 4 个 Android ABI）。
- main 的 [Acceptance and Release 52655909628](https://github.com/LegspCpd/lc/actions/runs/52655909628)
  首轮成功：默认安装+真实 Chromium `1 passed (25.2s)`，无 root 档 `1 passed
  (23.7s)`；日志 `.tmp/v216-final-default.log`、`.tmp/v216-final-rootless.log`。
  推送 main 不发布资产，相关作业按设计跳过。
- 在该绿色基线创建并推送 annotated tag `v2.16.0`（标签对象
  `b1b4bddc76cdd4fbb14590f155422e2097cabcef` 指向 `b89f8eb`）。标签触发的
  [Test 52656424599](https://github.com/LegspCpd/lc/actions/runs/52656424599)
  **3/3 成功**、[Build 52656424943](https://github.com/LegspCpd/lc/actions/runs/52656424943)
  **18/18 成功**、[Acceptance and Release 52656605548](https://github.com/LegspCpd/lc/actions/runs/52656605548)
  **全部作业成功**。两档真实 Chromium 分别 `1 passed (26.6s)` / `1 passed
  (29.7s)`；随后草稿发布、从公开 Release 下载的两档 Linux 冒烟也成功
  （`.tmp/v216-tag-default.log`、`.tmp/v216-tag-rootless.log`、
  `.tmp/v216-public-smoke-default.log`、`.tmp/v216-public-smoke-rootless.log`）。
- [公开 Release v2.16.0](https://github.com/LegspCpd/lc/releases/tag/v2.16.0)
  已非草稿、非预发布，资产 ID `503285798`，UTC `2026-12-30T01:44:15Z` 发布，
  共 **36 项**：17 个 Linux/Android `.tar.gz`、对应 17 个 `.sha256` 边车、
  `install.sh` 和汇总 `SHA256SUMS`。公开冒烟报告实际下载的二进制为
  `v2.16.0 (b89f8eb…, built 2026-12-30T01:40:51Z, go1.24.13)`；默认档验证
  首次安装、systemd 启动、监听/认证边界、健康、幂等重部署和从公开 Release
  自更新；无 root 档验证公开下载、校验、用户态启动、profile/version 健康、
  认证边界和卸载清理。
- 本机另行从公开 Release 下载 `lc-linux-amd64.tar.gz`、其边车与 `SHA256SUMS`，
  实算 SHA-256 为
  `b6418643ba1dddca72c0c28f857d7872287fd8e1e484e1806964c78f294b0ec0`，
  与边车、汇总清单及 Releases API 服务端摘要一致。Android 产物只验证托管
  交叉编译，未声称真机运行；其他架构也未由本机执行。

本段是发布后补记在 main 的验证记录；正式标签和资产仍固定在上述已验收基线，
补记不改动发布二进制或校验和。

## 兼容、限制与后续

旧客户端、服务端、配置、bundle、`lc://`/`lc1://`、面板、fleet、配额和速率
策略均不因本工具改变；原有浏览器验收仍通过。新子命令本身不接入守护进程，
没有面板页面或配置项。它没有 pcap 文件压缩、pcapng 读取、IPv4/IPv6 分片重组、
TCP 流重组、VLAN 超过两层、未知链路类型、实时采集、匿名化、图表或自动基线
比较。统计未校准真实发送/接收时刻，线上长度可能含链路 padding/FCS，平均值
与分位数也不等于“流量像浏览器”的评分。

下一步仍是分批实现并实测 LC-REALITY 兼容性/独立审计、更多传输与调度以及
订阅/安全面板等在 [LC_VNEXT.md](LC_VNEXT.md) 标为未完成的项。这个版本只交付
离线观测基础，不收紧整个长期目标的未完成状态。
