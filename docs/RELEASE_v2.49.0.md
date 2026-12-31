# lc v2.49.0 — 在 Web 控制台直接编辑记录层整形档位与参数

发布日期：2027-01-01。

本版把 `v2.8.0` 前后已存在的 `browser` 记录层整形档及其五个参数接入 Web
控制台：“传输与指纹”卡的“流量整形”字段组现在可以选择 Legacy 或 Browser，
并直接编辑随机填充块数、静默覆盖、记录写入抖动、空闲掩护突发与开场 CHAFF
记录数。此前这些字段只能由管理员手工编辑客户端或服务端 JSON；本版不新增
算法、线格式、配置字段名、默认值或服务端端点，只补齐已有的后端能力在面板
和客户端 bundle 中的编辑入口。它仍是启发式流量整形，不是真实浏览器抓包
拟合、抗流量分析或抗审查保证。

## 面板行为与默认值

- “流量整形”字段组新增档位下拉框（`select.shaping-profile-select`），值只有
  `legacy` 与 `browser`；打开面板时，服务端回报 `lc_traffic_profile: "browser"`
  显示为 Browser，其余（省略、空字符串或 `legacy`）显示为 Legacy。随机填充
  （`padding_blocks`）与静默覆盖（`idle_cover_ms`）仍可编辑；发送前抖动
  （`lc_jitter_ms`）、空闲掩护突发（`lc_chaff_burst`）与开场 CHAFF 记录数
  （`lc_opening_padding`）只在 Browser 档启用，在 Legacy 档显示为 0 且禁用。
- 选择 Browser 时，界面把当前为零的输入预览为后端归一化将采用的默认值：
  `padding_blocks=12`、`idle_cover_ms=1800`、`lc_jitter_ms=4`、
  `lc_chaff_burst=3`、`lc_opening_padding=3`。此前已填写的非零值保持不变，
  例如 Legacy 中显式配置的 500 ms 静默覆盖切到 Browser 后仍是 500；管理员
  可在保存前继续修改。选择 Legacy 时三个仅 Browser 的字段归零并禁用，随机
  填充或静默覆盖若原本为零则保持零。
- Browser 档只接受非零整数：填充 1..64 块、静默覆盖 100..60000 ms、抖动
  1..500 ms、空闲掩护突发 1..16 帧、开场填充 1..8 帧。Browser 中把单个参数
  填 0 不会产生“关闭该项”的语义，Apply 会在本地拒绝并提示：“Browser 档
  要求随机填充为 1–64 的整数块、空闲覆盖为 100–60000 毫秒、抖动为
  1–500 毫秒、空闲掩护突发为 1–16 帧、开场填充为 1–8 帧。Browser 档中填 0
  不会单独关闭某项，只会改用默认值；请改用非零值或切换到 Legacy。”越界或
  非整数同样被界面拒绝，不发请求、不改变在线配置。Legacy 档中随机填充
  0..64、静默覆盖 0 或 100..60000 ms 的原规则不变。
- 保存继续使用受保护的 `PUT /api/transport` 与既有 `{"transport":{…}}` 请求，
  由服务端再次归一化并原子校验：Browser 零值补默认、仅 Browser 字段与 Legacy
  互斥、范围检查、失败恢复在线配置。成功后沿用 `server.json` 持久化、向新
  会话热应用、既有概览/审计/通知事件与 `transport.updated` 元数据；成功通知
  追加提示“整形档位与参数改动仅对之后建立的新会话生效”。已认证客户端需重新
  下载 bundle 并重启，面板不会主动推送到已分发客户端。

## 兼容与回退边界

- 不改变 LC-1 握手、记录层编码、任意载体（HTTPS/gRPC/WS/httpupgrade/QUIC）、
  QUIC 数据报/包信封、`lc://`/`lc1://` 链接、客户端或服务端 JSON 字段名与
  旧配置读取、后端默认档、旧客户端读取规则。Browser 的默认值、显式零值补
  默认与字段互斥在后端早已存在；本版只让面板生成同样的配置并在本地提前给出
  明确错误，避免把一个 Browser 中的 0 误当作单项禁用。
- 已有会话保留建立时的整形设置直到关闭；新会话才读取新设置。要恢复旧记录
  形态，把服务端与客户端都切回 Legacy（显式保存后三个新字段归零），再用
  新 bundle 重启客户端；`browser` 需要两端都识别其认证 `CHAFF` 等记录，旧端
  不保证互通。Legacy 并不关闭随机填充或静默覆盖：如需完全旧行为还应把
  `padding_blocks` 与 `idle_cover_ms` 设为 0。
- 这是参数编辑入口而非新的抗分析能力：不增加固定握手尺寸、自适应活跃突发、
  上下行解耦或伪造 HTTP 头，不隐藏外层包长/时序/方向/包数，也不提供真实
  浏览器一致性或独立安全审计。多节点故障转移、TUN、第三方订阅、ECH、
  XHTTP、LC-REALITY 与后量子证书均不由本版交付。

## 代码范围与回归验证

- `webui/src/types.ts` 增加 `TrafficProfile = "legacy" | "browser"`，并在
  `TransportConfig` 补充既有可选字段 `lc_traffic_profile`、`lc_jitter_ms`、
  `lc_chaff_burst`、`lc_opening_padding` 的类型。`webui/src/TransportPanel.tsx`
  在 `draftFromTransport`、dirty 比较与 `useEffect` 依赖中纳入四项；新增档位
  选择处理与 Browser 本地校验；五个字段随 `TransportUpdate` 一起提交。
  `webui/src/i18n.ts` 同步英文与简体中文标签、提示、错误与保存通知；
  `webui/src/styles.css` 为新档位下拉框复用既有选择框外观但不占用旧
  `.transport-select` 选择器。后端、CLI 与 API 形态未改，bundle 仍由既有
  序列化回显这些字段。
- `internal/panel/transport_api_test.go` 新增
  `TestBrowserShapingProfilePersistsAndExportsBundles`：校验 Browser 只写
  `lc_traffic_profile` 时归一化为 12/1800/4/3/3 并持久化到概览与 bundle；
  显式五参数（7/2500/19/6/4）原样回显；十种非法输入（各参数越界、未知档位、
  Legacy 携带任一仅 Browser 字段）返回 400 且在线配置不变；Legacy 显式
  padding 3、idle 400 时 profile 归一化为空且三个字段为 0；重启后概览、
  bundle 与 `server.json` 一致，再切回 Browser 显式值仍恢复。
- `e2e/tests/panel.spec.js` 扩展既有 gRPC 传输验收的真实 Chromium 场景：
  Legacy 初始仅 Browser 字段禁用归零；切 Browser 后零值显示默认并保留已填
  非零 padding/idle；抖动 0、501 与开场 9 均得到明确错误提示且不保存；
  合法五参数 Apply 成功通知含新会话限定，刷新后档位、值、启用状态与
  dirty=false 保留；切回 Legacy 三字段归零、显式 padding 3/idle 500 保存，
  刷新恢复；随后既有安装客户端仍按 Legacy 实测代理回环。测试只用合成配置
  和本地回环，不声称真实网络抓包拟合或抗分类评估。
- 文档同步：`README.md`、`docs/TRANSPORTS.md` §3.1、`docs/DASHBOARD.md`、
  `docs/LC_VNEXT.md` 与本发布说明。自动化验收只在 GitHub Actions 执行，
  包括 Dashboard 类型检查/Vite 构建、Go 单测与竞态、shell/浏览器测试语法、
  多平台构建、默认与 rootless 真实安装的 Chromium 验收和公开产物下载核验。

## 候选与正式证据

功能提交为 `8f972e4`（`feat(panel): expose browser traffic shaping controls`，
北京时间 00:48:38），随后修订提交
`88bb7b53c036473acc3d1feffabd9e8bd2a22387`
（`fix(panel): keep shaping profile select out of legacy selector`，00:55:36）。
首轮 main 候选的
[非标签验收 #53002901375](https://github.com/LegspCpd/lc/actions/runs/53002901375)
在默认与 rootless 两档真实 Chromium 中均失败：新档位下拉框复用了
`.transport-select`，使既有指纹选择器的 strict locator 同时匹配两个元素。
修订提交改用独立的 `.shaping-profile-select` 样式类，不改变旧控件选择器；
随后该提交的
[Test #53003662406](https://github.com/LegspCpd/lc/actions/runs/53003662406)
于北京时间 00:55:31–00:57:41 三个作业全部成功（Dashboard 类型检查 + Vite
00:55:51–00:56:07、Linux amd64 单测 00:56:14–00:57:05、Race/格式/shell/
浏览器测试语法 00:56:09–00:57:41），
[Build #53003662332](https://github.com/LegspCpd/lc/actions/runs/53003662332)
于 00:55:31–00:56:41 十八个作业全部成功。非标签
[Acceptance and Release #53003830663](https://github.com/LegspCpd/lc/actions/runs/53003830663)
于 00:56:43–00:59:58 完成暂存与两档真实 Chromium 验收：默认档
00:58:17–00:59:50 `4 passed (51.7s)`、rootless 档 00:58:18–00:59:58
`4 passed (45.7s)`，发布与公开下载作业按设计跳过。该非标签运行中的面板用例
已执行本版新增的 Browser/Legacy 交互断言。

所有编译、竞态、测试、真实安装验收与构建只在 GitHub Actions 执行；本地仅做
`gofmt`、`git diff --check` 与 `node --check` 静态检查，以及发布后的公开下载
校验。第一轮失败运行没有被计为通过证据。

### 正式标签与公开产物

附注标签 `v2.49.0`（对象 `7b6beef2f87cc9aaf516c273887aa63cfa672569`）指向
上述 `88bb7b5`。正式标签触发的
[Test #53004606978](https://github.com/LegspCpd/lc/actions/runs/53004606978)
于北京时间 01:02:05 开始、01:04:18 完成，三个作业全部成功：
Dashboard 类型检查/Vite（01:02:24–01:02:47）、Linux amd64 测试
（01:02:53–01:03:42）以及 Race/格式化/shell/浏览器测试语法
（01:02:53–01:04:17）。其中编译并运行了全部既有 Go 测试与新增
`TestBrowserShapingProfilePersistsAndExportsBundles`。
[Build #53004606931](https://github.com/LegspCpd/lc/actions/runs/53004606931)
于 01:02:05 开始、01:03:23 完成，18 个作业全部成功。

[Acceptance and Release #53004801456](https://github.com/LegspCpd/lc/actions/runs/53004801456)
于 01:03:25 开始、01:07:58 完成，六个作业全部成功：

| 作业 | 北京时间 | 验证内容 |
| --- | --- | --- |
| Verify tests and stage artifacts | 01:03:31–01:04:58 | 核对测试结果并暂存发布制品 |
| Default install + real Chromium acceptance | 01:05:00–01:06:35 | 默认安装与真实 Chromium 验收，`4 passed (48.0s)` |
| Rootless user install + real Chromium acceptance | 01:05:00–01:06:23 | 普通用户安装与真实 Chromium 验收，`4 passed (46.9s)` |
| Publish tagged release assets | 01:06:48–01:07:35 | 发布正式标签资产 |
| Download published Linux release and smoke-test install | 01:07:37–01:07:57 | 下载公开 Linux 产物并实装、卸载 |
| Download published Linux release and smoke-test rootless install | 01:07:38–01:07:50 | 无 sudo 下载、安装并卸载 |

两档安装验收中的 `tests/panel.spec.js` 均已扩展到本版的真实浏览器链路：
档位切换、仅 Browser 字段启用/禁用、零值预览、单字段零与越界报错、合法五参数
保存通知、刷新后持久化、切回 Legacy 并恢复已安装客户端所需的测量配置。

公开 Release [lc v2.49.0](https://github.com/LegspCpd/lc/releases/tag/v2.49.0)
（ID `505629178`）于北京时间 01:07:33 发布（GitHub API `published_at` 为
`2026-12-31T17:07:33Z`），非草稿、非预发布。GitHub API 报告 **36 个资产、
273532485 字节**：17 个 Linux/Android 目标压缩包、对应的 17 个独立
`.sha256`、总表 `SHA256SUMS` 与 `install.sh`，全部为已上传状态且均带
`sha256:` 摘要。本次从公开 Release 实际下载全部 36 个文件（273532485 字节）：
本地 SHA-256 与 GitHub API `digest` 逐一比较 36 项一致、零不匹配；17 个压缩包
与 `SHA256SUMS` 逐项匹配，17 个独立 `.sha256` 与总表一致，总表 17 条记录
全部合法。作为定位值，公开 `lc-linux-amd64.tar.gz`（16799702 字节）的
SHA-256 是 `fc16fedc573880164b33c5bdf6565b404369be7cfc0810c24dbc30a2a619e61c`，
`install.sh`（7862 字节）是
`55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`，
`SHA256SUMS`（1506 字节）是
`87c3f6176f05c7473b841ca4bf669369684f1fae30defa4c9e0fdb39f30443e4`。

这些证据确认本版 Go 面板回归、真实 Chromium 整形控件验收、构建、安装、公开
下载与校验链通过；浏览器验收使用合成配置和本地环回，不构成真实网络流量
分类、浏览器抓包拟合、抗审查或独立审计证明。
