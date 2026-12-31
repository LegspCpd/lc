# lc v2.48.0 — 离线流量诊断只读支持 gzip 压缩输入

发布日期：2027-01-01。

本版为实验性离线诊断命令 `lc traffic-report` 与 `lc traffic-compare` 的文件
输入增加 gzip 透明读取：文件内容以 gzip magic `1f 8b` 开头时先流式解压，再
交给 `v2.47.0` 的 classic pcap/pcapng 只读解析器。它不是新的捕获格式、
不是加密或脱敏，也不改变两个稳定 JSON schema（`lc-traffic-report/v1`、
`lc-traffic-compare/v1`）、统计口径或既有 classic pcap/pcapng 行为。本版没有
修改 LC-1 握手、记录层、外层载体、QUIC 数据报、配置字段、默认值、Web 控制台
或客户端 bundle；不抓包、不解密、不执行捕获内容、不联网、不改写输入文件。

## 文件识别与 gzip 行为

- `AnalyzePCAPFile`、`CompareTrafficFiles`、`lc traffic-report -pcap FILE` 与
  `lc traffic-compare -baseline FILE -candidate FILE` 从本版起可按内容透明
  读取单层 gzip 压缩的 classic pcap 或 pcapng。文件前两字节为 `1f 8b` 时由
  `compress/gzip` 解码，否则保持原读取路径；判断不看 `.gz` 等扩展名，名为
  `.gz` 的未压缩捕获仍按 classic pcap/pcapng magic 解析。`-pcap`、`-baseline`、
  `-candidate` 参数和用法不变，帮助文本补充了可选 gzip。
- 解压是流式的，不在内存保留完整捕获。gzip 头中的 Name、Comment、Extra、
  ModTime、OS 仅由标准库解析后忽略，不进入报告、输出或定位文案。多个串联
  gzip member 默认按 RFC 1952 当作同一条连续解压字节流；只有整体构成一条有效
  捕获才成功，不把每个 member 当成单独捕获。gzip 内再套 gzip、zip/xz/bzip2/
  zstd 或外部解压命令均不在支持范围。
- gzip 校验和与长度 trailer 在读到流末尾时验证。无效 gzip 头、损坏校验、
  截断 member、有效 member 后尾随非 gzip 垃圾、空解压载荷、解压后不是受支持
  捕获均返回非零错误，不输出部分报告，不静默截断、补零或跳过损坏段。
  `traffic-compare` 两侧分别判断 raw/gzip，可任意混用，错误保留 baseline /
  candidate 归属；该函数仍按 baseline 后 candidate 顺序串行读取。
- gzip 解压字节预算固定为 4 GiB（`4,294,967,296` 字节）。恰好在预算处结束
  且校验有效的捕获允许解析；用完后额外探测到一个解压字节即返回非 EOF 的
  解压上限错误，不把超限当成正常文件末尾。该预算只约束 gzip 文件边界，
  独立于 `-max-packets` / `-max-flows`、单包 1 MiB 与 pcapng 块 16 MiB 限制，
  调高记录/流限额不会放宽它。它是有限的解压字节预算，不是通用沙箱、CPU
  配额、内存隔离或处理速度保证；未压缩输入不经过该解压预算。
- `AnalyzePCAP` 与 `CompareTrafficCaptures` 的 `io.Reader` 形式仍是捕获字节
  API，调用者传入的 reader 必须已经提供解压后的 classic pcap/pcapng 字节；
  它们不会嗅探或解压 gzip。只有文件入口负责透明 gzip。两个命令输出、JSON
  schema、分桶、百分位、限额与统计排序均不变，也不回显输入是否压缩。
- gzip 只减少磁盘表示，不匿名化源/目的地址、端口、包长或时间戳，不是加密、
  混淆或抗探测。真实抓包参数评估、对照组、LC-REALITY 与独立审计仍未由本
  工具交付。

## 代码范围与回归验证

- 新增 `internal/lc/pcap_gzip.go`（仅标准库 `bufio`、`compress/gzip` 等）：
  `openTrafficCaptureFile` 以 `bufio.Reader.Peek(2)` 识别 gzip magic，
  `gzip.NewReader` 失败时关闭底层文件并返回错误；`trafficCaptureFile` 统一
  转发 `Read` 并在 `Close` 同时关闭 gzip 与文件；`trafficDecompressedLimitReader`
  限制交给解析器的解压字节数并保留超限错误；`openTrafficCaptureFileLimited`
  是供单测以小预算触达边界的内部入口。`maxTrafficDecompressedBytes` 固定为
  4 GiB。
- `internal/lc/pcap.go` 的 `AnalyzePCAPFile` 与 `internal/lc/traffic_compare.go`
  的 `CompareTrafficFiles` 改走文件打开助手，保留原文件名/上下文错误文案；
  移除不再使用的 `os` 导入，reader 语义、classic pcap/pcapng 解析器、限额与
  schema 不变。`cmd/lc/main.go` 仅更新 `-pcap` / `-baseline` / `-candidate`
  帮助文本。
- 新增 `internal/lc/pcap_gzip_test.go`，含 gzip 夹具与临时文件助手及五个顶层
  测试：`TestAnalyzePCAPFileReadsGzipClassicAndPCAPNG` 核对 gzip 包装的混合流
  classic pcap/pcapng 与原始报告完全相等、带 Name/Comment/Extra/ModTime/OS
  元数据仍相等、扩展名不参与判断、名为 `.gz` 的 raw 文件仍成功、reader API
  不隐式解压；`TestAnalyzePCAPFileReadsMultiMemberGzip` 在任意字节偏移切分
  two-member gzip 并验证还原同一报告；`TestCompareTrafficFilesWithGzipInputs`
  验证两侧 gzip、gzip/raw 互混与原始比较深度相等及相同 gzip 三项距离为零；
  `TestAnalyzePCAPFileRejectsDamagedGzip` 覆盖无效头、截断、校验和损坏、
  尾随垃圾、空载荷、非捕获载荷及 compare 两侧错误归属；
  `TestTrafficGzipDecompressedByteLimit` 核对恰好等于预算可读、少一字节时
  `io.ReadAll` 与 `AnalyzePCAP` 均得到解压上限错误且无部分报告、预算充足
  得到原报告、非正预算被拒绝。
- 文档同步：`README.md`、`docs/TRAFFIC_REPORT.md`、`docs/LC_VNEXT.md` 与本
  发布说明。自动化验收只用合成小夹具，不是对真实压缩抓包、大文件吞吐或
  抗解压炸弹的压测；既有 pcapng/classic、比较、Go 单测、竞态、构建、安装与
  浏览器回归仍需全部通过。

## 候选与正式证据

实现提交为 `df1e7e5dc7f8250780e4be89f7e8f5592babc80d`
（`feat(traffic): accept gzip-compressed capture inputs`，北京时间
2027-01-01 00:02:40）。其 main 上
[Test #52995793984](https://github.com/LegspCpd/lc/actions/runs/52995793984)
3/3（北京时间 00:02:47–00:04:39）、
[Build #52995794030](https://github.com/LegspCpd/lc/actions/runs/52995794030)
18/18（00:02:47–00:04:18）；非标签
[Acceptance and Release #52996033577](https://github.com/LegspCpd/lc/actions/runs/52996033577)
（00:04:21–00:07:02）完成暂存以及默认/rootless 两条真实 Chromium 验收，
按设计跳过发布与公开下载作业，不能当作正式发布证据。所有编译、竞态、
测试、真实安装验收与构建只在 GitHub Actions 执行，本地仅做 `gofmt` 与
`git diff --check` 静态格式化/差异检查。

### 正式标签与公开产物

附注标签 `v2.48.0`（对象 `60ed8cf6f33d670fc0dad13a1e87b1e9e11185cd`）
指向上述 `df1e7e5`。正式标签触发的
[Test #52996511806](https://github.com/LegspCpd/lc/actions/runs/52996511806)
于北京时间 00:07:30 开始、00:09:23 完成，三个作业全部成功：
Dashboard 类型检查/Vite（00:07:37–00:07:50）、Linux amd64 测试
（00:07:55–00:08:39）以及 Race/格式化/shell/浏览器测试语法
（00:07:52–00:09:22）。其中 Linux amd64 测试编译并运行新增 gzip 合成夹具
单测（五个顶层测试）与全部既有 classic pcap、pcapng、比较及回归测试。
[Build #52996511871](https://github.com/LegspCpd/lc/actions/runs/52996511871)
于 00:07:30 开始、00:08:42 完成，18 个作业全部成功。

[Acceptance and Release #52996693989](https://github.com/LegspCpd/lc/actions/runs/52996693989)
于 00:08:43 开始、00:13:18 完成，六个作业全部成功：

| 作业 | 北京时间 | 验证内容 |
| --- | --- | --- |
| Verify tests and stage artifacts | 00:08:46–00:10:00 | 核对测试结果并暂存发布制品 |
| Default install + real Chromium acceptance | 00:10:03–00:11:43 | 默认/root 安装与真实浏览器既有验收，`4 passed (43.2s)` |
| Rootless user install + real Chromium acceptance | 00:10:03–00:11:53 | 普通用户安装与真实浏览器既有验收，`4 passed (42.6s)` |
| Publish tagged release assets | 00:12:00–00:12:53 | 发布正式标签资产 |
| Download published Linux release and smoke-test install | 00:12:56–00:13:18 | 下载公开 Linux 产物并实装、卸载 |
| Download published Linux release and smoke-test rootless install | 00:12:56–00:13:08 | 无 sudo 下载、安装并卸载 |

公开 Release [lc v2.48.0](https://github.com/LegspCpd/lc/releases/tag/v2.48.0)
（ID `505573238`）于北京时间 00:12:50 发布
（GitHub API `published_at` 为 `2026-12-31T16:12:50Z`），非草稿、非预发布。
GitHub API 报告 **36 个资产、273317180 字节**：17 个 Linux/Android 目标
压缩包、对应的 17 个独立 `.sha256`、总表 `SHA256SUMS` 与 `install.sh`，全部
为已上传状态且均带 `sha256:` 摘要。本次另行从公开 Release 下载全部 36 个
文件（273317180 字节）：17 个压缩包的 SHA-256 与 `SHA256SUMS` 逐项匹配，
17 个独立 `.sha256` 与总表一致；再将每个本地文件的 SHA-256 与 GitHub API
的 `digest` 逐一比较，36 项全部一致、零不匹配。作为定位值，公开
`lc-linux-amd64.tar.gz`（16787775 字节）的 SHA-256 是
`2aed830803b6d5e4bd6ce61589a4ce7314255d7e0b727314897a850cb7043f49`，
`install.sh`（7862 字节）是
`55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`，
`SHA256SUMS`（1506 字节）是
`9902c388f8734d0f36dbb82e1e9a5ba9c834a8fe0b5e2523a777dabde4564594`。
这些证据确认本版 gzip 输入单测、既有回归、构建、安装、公开下载与校验链
通过；真实浏览器验收运行的是既有控制台用例，不是 gzip 界面（本版无界面
改动），也不构成真实压缩抓包、抗解压炸弹压测或抗探测证明。
