# lc v2.46.0 — 原生 QUIC 数据报单擦除异或校验接入面板与 bundle

发布日期：2026-12-31。

本版把 `v2.45.0` 引入的默认关闭的实验字段 `transport.lc_quic_datagram_fec`
接入 Web 控制台与客户端 bundle 下发。它启用的仍是已有的单擦除异或校验帧
`LC1E`：仅当 `mode: "quic"`、`lc_quic_datagrams: true` 且
`lc_quic_datagram_fragment_size` 为非零整数（`128..1200`）时可用；阈值下限
不要求 `134`，也不要求同时启用 `LC1P` 填充、冗余副本或发送前延迟。线格式、
恢复边界、计量方式与默认值均未改变；不新增端点、配置文件、配置版本或
传输模式，也不把本档升级为通用纠删码、确认/重传或性能保证。

## 面板行为与默认值

- Web 控制台“外层传输与 TLS 指纹”卡在“原生数据报固定长度填充”复选框
  之后新增默认未勾选的“单擦除异或校验帧 · 实验性”复选框（英文界面为
  “Single-erasure XOR parity frame · Experimental”）。它只在 `quic` 载体、
  原生数据报启用且分片阈值非零时可用。
- 分片阈值改为 `0`、关闭原生数据报或切换非 QUIC 载体时，该草稿随其它
  依赖项一并清除；恢复合法阈值不会暗中恢复旧选择。阈值从 `134` 以上降到
  `133` 时仍会清除并禁用填充，但本字段无需 `134` 下限，保持可用且不自动
  勾选。
- 保存沿用受保护的 `PUT /api/transport`，同步写入 `panel.json` 与
  `server.json`，客户端 bundle 的 `client.json` 原样携带该布尔值。面板
  载入含该字段的配置时如实显示其勾选状态；从面板重新保存不再把该字段
  清零。会话在建立时固定传输快照，更改只对新建连接生效。
- 提交前面板再次校验：若 `lc_quic_datagram_fec` 为真，而原生数据报未启用
  或分片阈值为 `0`，显示本地错误且不发送请求。服务端仍独立执行
  `NormalizeTransport`：缺任一依赖、非 `quic` 载体的启用请求或非布尔值
  都返回 `400`，且不改变在线配置。

## 兼容与回退边界

- `lc_quic_datagram_fec` 仍是默认省略/`false` 的 JSON 布尔值。旧版二进制
  采用严格 JSON 解析，遇到未知字段会拒绝载入配置；回退前应在面板取消
  勾选并应用（或手工删除该字段/改为 `false`），协调重启两端。
- 两端各自按需启用发送与恢复，不做能力协商、探测或自动降级。启用发送端
  仍只在每条实际分片的原生消息上附加一帧 `LC1E`，位于全部 `LC1F` 数据片
  及其冗余副本之后；未分片消息仍为单个 `LC1D`。仅启用一端不会改变另一端
  的期望。
- 恢复窗口与限制沿用 `v2.45.0`：每个会话至多 32 条未完成消息、五秒单调
  寿命与 256 条近期完成窗口；只在其余所需数据片与校验帧仍在窗口内且恰
  缺一个数据片时补回，随后仍走原有完整性、认证、解码与队列边界。校验帧
  按实际线上字节计入相应方向的记录流量，不保证到达、时延、吞吐或抗流量
  分析。

## 代码范围与回归验证

- `webui/src/types.ts` 为 `TransportConfig` 增加 `lc_quic_datagram_fec`；
  `webui/src/i18n.ts` 增加中英文标签、说明与本地校验文案；
  `webui/src/TransportPanel.tsx` 增加草稿字段、脏检查、依赖校验、请求体
  字段、模式/开关清除规则与复选框。Go 传输与应用层实现未改动。
- `internal/panel/transport_api_test.go` 的
  `TestTransportSelectionPersistsAndExportsBundles` 追加断言：合法保存
  回显，`quic` 原生数据报开启但缺分片阈值、缺原生数据报、`https` 载体及
  字符串值四类非法请求返回 `400` 且在线配置不变；bundle 的 `client.json`
  原样包含该字段；重建面板后 `overview` 与 `server.json` 均保留；只启用
  该字段与 `128` 字节分片阈值、不带填充/冗余/延时的配置也合法。
- `e2e/tests/panel.spec.js` 的真实 Chromium 验收追加覆盖：初始未选并禁用；
  仅开原生数据报时仍禁用；阈值 `64`/`512` 时启用但未选；降到 `133` 只清
  填充而本字段保持可用；阈值清零清除并禁用，恢复 `512` 后启用但仍未选；
  勾选后保存、刷新仍勾选且无未保存标记；切换非 QUIC 再切回后未选并禁用。

## 候选与正式证据

实现提交为 `940a3e9db6e04c2db8f81ecbf86d08d57e7715c8`
（`feat(panel): expose QUIC datagram parity recovery in dashboard and
bundles`）。其 main 上
[Test #52970777067](https://github.com/LegspCpd/lc/actions/runs/52970777067)
3/3（北京时间 21:11:53–21:13:27）、
[Build #52970777028](https://github.com/LegspCpd/lc/actions/runs/52970777028)
18/18（21:11:53–21:13:02）；非标签
[Acceptance and Release #52970947919](https://github.com/LegspCpd/lc/actions/runs/52970947919)
（21:13:04–21:16:01）完成暂存以及默认/rootless 两条真实 Chromium 验收，
按设计跳过发布与公开下载作业，不能当作正式发布证据。所有编译、竞态、
测试、真实安装验收与构建只在 GitHub Actions 执行，本地仅做静态格式化与
差异检查。

### 正式标签与公开产物

附注标签 `v2.46.0`（对象 `ec7b1ffe7b744129cc2c923ed1d92e92e66dce22`）
指向上述 `940a3e9`。正式标签触发的
[Test #52971762072](https://github.com/LegspCpd/lc/actions/runs/52971762072)
于北京时间 21:18:49 开始、21:20:26 完成，三个作业全部成功：
Dashboard 类型检查/Vite（21:18:54–21:19:05）、Linux amd64 测试
（21:19:12–21:19:59）以及 Race/格式化/shell/浏览器测试语法
（21:19:11–21:20:26）。
[Build #52971762083](https://github.com/LegspCpd/lc/actions/runs/52971762083)
于 21:18:49 开始、21:20:12 完成，18 个作业全部成功。

[Acceptance and Release #52971963703](https://github.com/LegspCpd/lc/actions/runs/52971963703)
于 21:20:13 开始、21:24:14 完成，六个作业全部成功：

| 作业 | 北京时间 | 验证内容 |
| --- | --- | --- |
| Verify tests and stage artifacts | 21:20:20–21:21:05 | 核对测试结果并暂存发布制品 |
| Default install + real Chromium acceptance | 21:21:07–21:22:49 | 默认/root 安装与真实浏览器验收，`4 passed (41.2s)` |
| Rootless user install + real Chromium acceptance | 21:21:07–21:22:33 | 普通用户安装与真实浏览器验收，`4 passed (47.3s)` |
| Publish tagged release assets | 21:23:06–21:23:53 | 发布正式标签资产 |
| Download published Linux release and smoke-test install | 21:23:55–21:24:13 | 下载公开 Linux 产物并实装、卸载 |
| Download published Linux release and smoke-test rootless install | 21:23:55–21:24:01 | 无 sudo 下载、安装并卸载 |

公开 Release [lc v2.46.0](https://github.com/LegspCpd/lc/releases/tag/v2.46.0)
（ID `505391023`）于 21:23:51 发布，非草稿、非预发布。GitHub API 报告
**36 个资产、272867037 字节**：17 个 Linux/Android 目标压缩包、对应的
17 个独立 `.sha256`、总表 `SHA256SUMS` 与 `install.sh`，全部为已上传状态
且均带 SHA-256 摘要。本次另行从公开 Release 下载全部 36 个文件：17 个
压缩包的 SHA-256 与 `SHA256SUMS` 逐项匹配，17 个独立 `.sha256` 与总表
一致；再将每个本地文件的 SHA-256 与 GitHub API 的 `digest` 逐一比较，
36 项全部一致、零不匹配。作为定位值，公开 `lc-linux-amd64.tar.gz` 的
SHA-256 是
`1981f285f117242f6971a3d9345958bf4a6a4da68bfeba8c7d1979106fab449c`，
`install.sh` 是
`55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`，
`SHA256SUMS` 是
`fa139197f9ada30178eed76ecac3ae3869de537c6e35c8de9ff5681f246f4452`。
这些证据确认面板接线、测试、安装、公开下载与校验链通过；不改变上文
实验范围和旧客户端兼容边界。
