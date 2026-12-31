# lc v2.48.0 — 离线流量诊断只读支持 gzip 压缩输入

发布日期：待正式发布后回填。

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

实现提交与 main 上的 Test、Build、非标签 Acceptance 结果待 GitHub Actions
运行后回填。所有编译、竞态、测试、构建、真实安装验收只在 GitHub Actions
执行，本地仅做静态格式化与差异检查。

### 正式标签与公开产物

正式标签 `v2.48.0` 的 Test/Build/Acceptance、Release ID、资产数与字节数、
独立下载核验与 SHA-256 定位值待发布后回填。
