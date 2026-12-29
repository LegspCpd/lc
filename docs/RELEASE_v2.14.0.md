# lc v2.14.0 — 实验性按身份有效载荷聚合限速

`v2.14.0` 是继 `v2.13.1` 之后的实验性增量。它保留 LC-1 线协议、客户端
bundle、既有加密、到期、并发会话与持久化配额行为，为 `lcd` 面板管理的接入
增加**默认关闭的每客户端有效载荷聚合限速**。它是本地发送背压和软整形，
不是物理链路限速器、计费系统、按内容分类引擎、原生 UDP 加速或 Brutal
带宽补偿。

## 新能力

- **按身份配置，默认保持不限速**：`PATCH /api/clients/{id}` 与客户端 DTO
  增加 `traffic_rate_bytes_per_sec`。`0` 或省略表示不限，正的上限为
  `1 TiB/s`（`1 << 40` 字节/秒）；负数、小数、越界值和相邻字段的
  不兼容更新在落盘前拒绝。旧状态缺少该字段时以不限读取，不因读取而重写。
  速率由管理面保存到 `panel.json`，不进入客户端配置、bundle 或线协议；
  独立 `lc server` 不执行面板策略。设置变化沿用已保存的 `client.updated`
  通知，`changed` 含 `traffic_rate_bytes_per_sec`。
- **面板配置与直观反馈**：“客户端 → 访问设置”新增
  “速度上限（MiB/s）”；界面最多六位小数，提交时换算为整数字节/秒。
  空白或零表示不限。客户端列表以 Rate cap 和字节速率单位显示已生效的值；
  它与持久化配额分开，不把当前生效速率显示成实测吞吐。非法精度、负数或超过
  `1,048,576 MiB/s` 的值在浏览器和 API 侧拒绝。
- **共享令牌桶与本地写入整形**：同一身份的所有已准入 LC-1 会话、所有传输
  模式及 TCP/UDP 共用一个进程内令牌桶，按上下行成功交给下一跳的 SOCKS 应用
  载荷字节计费。桶容量为 `clamp(rate, 16 KiB, 8 MiB)`；TCP 每轮最多申请
  `clamp(rate/16, 64 B, 32 KiB)` 的切片额度，信用不足则等待实际补充后再写。
  普通 UDP 数据报需等桶具备整包信用；大于桶容量的单个数据报先等满桶，再
  一次性放行并形成债务。握手、认证标签、填充、CHAFF、控制消息及 HTTP/2、
   TLS、QUIC 外层开销不占该桶。SOCKS UDP 头也不占应用载荷桶。
- **有界但仍是软语义**：桶初始可用信用为
  `max(min(rate, capacity), slice)`，空闲只补到容量，保留初始及空闲突发；
  定时器、调度、RTT、上游拥塞与在途队列均可影响短时观测。超大 UDP 单包可
  超过桶容量，UDP 发送失败或短写不退还已授信额度；TCP 获授后的部分未写额度
  同样不退还，但持久化配额只按实际写入字节累计。它不承诺每毫秒匀速、单流
  最低延迟或严格公平，也不把已交给下一跳的数据召回。
- **热更新、取消与生命周期**：对仍存活会话保存新速率后，同值保存不重置
  信用；改为另一正值会重置桶并按新值立即重算，改为不限会唤醒等待者并允许
  后续写入。已批准切片不撤回，因此降速后仍可能有少量已授信在途块完成。
  吊销、到期、并发名额或配额撤销会取消相应等待；仅结束一条多路复用流不会
  影响同会话其他流。配额累计与限速互相独立：重置配额不清速，清速不抹配额。
  桶不落盘，进程重启或身份轮换为新 ID 时重新获得初始信用；旧身份在途会话
  仍只从自己的旧桶取信用，不迁移到新身份，也不提供跨进程分布式协调。

完整字段、算法边界与界面说明见
[DASHBOARD.md](DASHBOARD.md#有效载荷聚合限速实验性)；协议与优先级状态见
[LC_VNEXT.md](LC_VNEXT.md)。该清单中标为未实现的机型级 TUN、原生
Brutal、第三方 Salamander 互操作、ECH、后量子迁移、订阅与 REALITY 等并未随
本版交付。

## 验证与边界

实现提交为 `d4c7b94`。同提交的托管测试发现一处未使用变量和三个对实时补桶
过严的断言：测试在调用之间经过真实时间，信用理应增长。生产代码保持真实
时钟；修复提交 `0205ab6` 为 `payloadRateBucket` 增加可注入的时钟入口，仅在
相关单测中固定时钟消除调度依赖，仍保留真实定时等待的取消、整包与超额债务
用例，未通过放宽产品断言掩盖失败。

代码提交 `0205ab635e6ba8dc74e5e48fa56e018fbfeae5cd` 的远程结果：

- [Test 52636516871](https://github.com/LegspCpd/lc/actions/runs/52636516871)
  **3/3 成功**：Dashboard 类型检查与 Vite 构建、Linux amd64 单元/回环集成
  与 vet、竞态/格式/脚本及浏览器测试语法检查。
- [Build 52636516876](https://github.com/LegspCpd/lc/actions/runs/52636516876)
  **18/18 成功**：Web 构建、13 个 Linux 目标及 4 个 Android ABI。Android
  只交叉编译和静态校验，没有在设备上运行。
- [Acceptance and Release 52636751459](https://github.com/LegspCpd/lc/actions/runs/52636751459)
  在 attempt 2 **成功**，暂存、默认 systemd 与 rootless 两档真实 Chromium
  验收均通过。首次尝试的 rootless 作业通过，耗时 28.7 秒；默认作业在安装
  启动阶段因 GitHub runner 自带的 `outbound-proxy` 已占用 `127.0.0.2:443`
  而无法绑定 `:443`，不是产品测试断言失败，也没有把该次失败改写为通过。
  重跑拿到无冲突 runner 后，**不传任何端口或服务覆盖**的默认安装与归档
  Chromium 场景于 26.7 秒通过。该次由 `main` push 触发，因此发布和公网安装
 作业按设计跳过；正式标签的发布结果在完成后归档至
  [DEPLOYMENT_SMOKE.md](DEPLOYMENT_SMOKE.md)。

验证后的文档提交 `0faa7588eaa770fcb8dbc0ae9588101151f12433` 在 `main`
push 上再次完整通过 [Test 52638665847](https://github.com/LegspCpd/lc/actions/runs/52638665847)
（3/3）、[Build 52638666055](https://github.com/LegspCpd/lc/actions/runs/52638666055)
（18/18）与 [Acceptance 52638855150](https://github.com/LegspCpd/lc/actions/runs/52638855150)
的暂存、默认及 rootless 真实 Chromium 验收。随后才创建带说明的正式标签，
对象为 `bc46e0e599478114a0e10fd1caa91f180f959374`，指向该提交。
[Test 52639357062](https://github.com/LegspCpd/lc/actions/runs/52639357062)
3/3、[Build 52639357051](https://github.com/LegspCpd/lc/actions/runs/52639357051)
18/18 与 [Acceptance and Release 52639557078](https://github.com/LegspCpd/lc/actions/runs/52639557078)
6/6 均于 attempt 1 成功；两档标签内 Chromium 场景分别用时 22.9 秒和
27.6 秒，发布及两项从公开 Release 实际安装的根档/无 root 冒烟均完成。

[v2.14.0](https://github.com/LegspCpd/lc/releases/tag/v2.14.0) 已于
`2026-12-29T23:51:33Z` 公开，GitHub `releases/latest` 指向该版本，36 个资产
全部上传。工作区从公开地址匿名下载的 `SHA256SUMS` 含 17 个归档摘要，与
API 记录逐项一致；实际下载的 `lc-linux-amd64.tar.gz`（15972834 字节）哈希
`8ad023cd7c91a95acf38591b93e4626f2788756091b8b846005fc2db27d8335a`
通过摘要文件校验。账本自身的 SHA-256 为
`db1c8a04ce7903d2e038927590784cfb1e859d14635d64722c0b94f619e5445f`。
这些是下载及哈希核对，本机没有执行发布二进制；运行证据来自上述临时
Ubuntu runner 和真实 Chromium，不构成第三方审计或公网性能测量。

新增 Go 单测覆盖正值/不限的运行行为、TCP 切片和等待、整 UDP 数据报边界、
超大单包的有限债务、取消不污染同身份信用、共享桶跨会话/上下行/TCP+UDP
计量、零值与上下限校验、配额与限速独立重置、热更新及撤销回收、轮换不迁移
旧桶，以及真实定时器下的等待与取消。真实安装的 Chromium 场景验证面板输入
精度/上限拒绝、保存与刷新保留、未配置时隐藏限速标签、清除后恢复不限，并让
已安装的 `lc` 经 SOCKS5 gRPC 回环传输 32787 字节双向回显：16 KiB/s、16 KiB
桶的全双工 64 KiB 载荷在墙钟上至少 2500 ms，之后核对遥测、持久化配额和
实际生效的 16384 字节/秒均保留。该墙钟下界是功能验收，不是公网吞吐基准或
精确速率测量。

## 限制

本版尚未经过第三方安全审计。所有真实运行仅限 GitHub Actions 的 Ubuntu
24.04 amd64；其余 Linux/Android 目标只构建、归档与静态校验。实验仅覆盖
所测本地面板、Chromium、socket 回环及前端/后端策略，不代表已在真实公网
线路实现精确限速、降低抖动、抗主动探测、绕过审查或提升吞吐。配置和算法
安全边界以源码、测试和 [DASHBOARD.md](DASHBOARD.md) 为准。
