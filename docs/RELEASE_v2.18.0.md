# lc v2.18.0：带中继准入确认的节点存活探测（实验性）

`v2.18.0` 为 `lc` 增加 `lc probe` 命令，并给 LC-1 记录层加入严格受认证的
`PING`（第 10 型）与 `PONG`（第 11 型）控制帧。它按 `fleet.json` 顺序对
启用节点完成真实握手，只有收到服务器准入后的加密 nonce 回显才报告成功。
这是对优先级 3 中多节点运维诊断的一小块补充，不是外部测速、自动故障转移、
连接迁移、新密码套件或抗审查有效性证明。完整命令与边界见
[PROBE.md](PROBE.md)，线格式见
[PROTOCOL.md](PROTOCOL.md#42-pingpong-控制帧v2180)。

## 使用与行为

```sh
# 按配置顺序探测全部启用节点，每节点默认 5 秒
lc probe -config /secure/fleet.json

# 单个启用节点，允许 100ms..30s 的每节点时限，输出稳定 JSON
lc probe -config /secure/fleet.json -node "东京-01" -timeout 3s -json
```

报告包含节点名、规范传输名、成功与否、成功时向上取整的 `latency_ms` 或
失败时的 `error`。超时归为 `timeout`，中断归为 `interrupted`；失败节点不会
阻止其余启用节点继续接受探测，报告写完后的退出码非零。`-json` 的
`format` 固定为 `lc.probe.v1`，其数组按探测顺序排列。

`latency_ms` 包含外层传输的建立或复用、双向 LC-1 认证、中继准入和控制往返，
不是纯 RTT；探针不打开代理目标，不证明 DNS、上游网站、目标端口、带宽、
出口质量或抗丢包。每次命令为各节点创建诊断客户端，完成后关闭，不改变正在
运行的 `lc fleet`、不参与其冷却或轮换，也不把结果写回配置。
中继仍把诊断客户端当作真实认证会话，适用原并发名额、配额、到期和停用
规则，并在会话期间产生协议计数；若同一身份的名额已被正常代理占用，探针
可能因名额不足失败，不能据此断言节点离线。

服务器只在会话已完成 LC-1 身份认证、获准进入会话后处理 `PING`。客户端提交
随机 16 字节 nonce，服务器通过同一条已认证加密记录回显，客户端完整比对后才
成功。因此修复了仅观察到客户端发出 Finished 就关闭会话的测试盲点：旧
`ProbeHandshake` 没有证明中继已收到最后一步或已准入。

## 兼容与安全边界

- 普通旧客户端不发送新控制帧，旧数据会话规则不变。探针向不支持新帧的旧
  中继发送 `PING` 会被当作未知帧断开；不能把旧服务器或未更新的独立部署
  视为已支持 `lc probe`。新命令应配合新版 `lc` / `lcd` 使用。
- 新帧沿用 AES-256-GCM 记录保护、方向序号和前向保密的临时密钥握手，没有
  新版本协商位、新 magic 或新安全证明。错角色、非零 flags/流 ID、长度错误
  与未准入请求按协议错误处理；合法但未请求或重复的服务器响应不阻塞读取，
  客户端只保留一个有界待响应槽位。
- 控制帧不建立代理流、不占流信用，也不计入已转发应用有效载荷；作为成功的
  认证记录费用仍属于原协议开销。`lc fleet` 的后台恢复仍按自身配置运行，
  不会自动调用新的探测命令。
- 报告是运维诊断数据，错误文本可能揭示本地配置解析细节；不要未经审查把
  任意报错当公网遥测上传。探针不是持续监控服务、状态 API、SLA 保证或第三
  方安全审计。

## 实现位置

- `cmd/lc/probe.go`：参数、逐节点时限、信号取消、顺序执行、人类/JSON 报告
  和退出状态。
- `internal/lc/probe.go`：从真实 LC-1 会话获取到加密随机 nonce 往返的可取消
  存活确认。
- `internal/lc/record.go`、`internal/lc/session.go`：新帧类型、角色与形状
  校验、服务器回显和有界客户端响应槽位。
- `internal/lc/probe_test.go` 及相关记录/会话测试：五载体回环、超时与配置
  错误报告、角色/长度/标志拒绝、nonce 匹配与连续未请求响应。

## 托管验证

所有 Go 编译、单测、竞态检查、交叉构建与真实 Linux 安装/Chromium 验收都在
GitHub Actions 执行；本机只做静态格式、差异与脚本语法检查，以及下载后的
校验，不在 Windows 上构建或运行产物。

### 功能代码 `e9aba5c`

最终代码提交 `e9aba5c7261673b1870ee3f231bc5cba80b829fe`：

- [Test 52666863310](https://github.com/LegspCpd/lc/actions/runs/52666863310)
  **全部成功**：Dashboard 类型检查与 Vite、Linux amd64 的 `go test -count=1
  -timeout=180s ./...`、`go test -race -count=1 -timeout=300s ./...`、竞态
  阶段其它格式/shell/浏览器脚本检查均通过。日志记录
  `internal/lc` 普通测试通过（3.853s）、竞态检测通过（6.460s），
  `cmd/lc`、`internal/notify`、`internal/panel`、`internal/selfupdate`
  也通过，无竞态失败；五载波真实回环验证了认证存活往返。
- [Build 52666863389](https://github.com/LegspCpd/lc/actions/runs/52666863389)
  **18/18 成功**：Dashboard 与 17 个 Linux/Android Go 目标。Android 为交叉
  编译与静态校验，不声称真机执行。
- [Acceptance and Release 52667030182](https://github.com/LegspCpd/lc/actions/runs/52667030182)
  暂存产物校验、默认 systemd 安装真实 Chromium、普通用户 rootless 安装
  真实 Chromium 均成功，浏览器场景分别 `1 passed (22.5s)` 与
  `1 passed (26.0s)`，并完成清理。此次是 `main` 推送验证，发布标签和公开
  下载复验三个 job 按设计跳过。既有浏览器场景是回归验证，没有单独通过
  已安装的 `lc probe` 二进制做探针命令端到端验收；新探针的主证据是上述
  托管 Go 五载体回环测试。

### 实际发现并修正的问题

1. 首版提交 `1d9a976` 的 [Test 52665461823](https://github.com/LegspCpd/lc/actions/runs/52665461823)
   失败：人类可读错误测试期望少了实际引号；服务端 Accepted 计数在异步握手
   路径中也可能晚于客户端返回。前一项是测试期望错误，后一项不能靠缩短
   客户端流程掩盖。
2. `c27f14b` 修正期望并等待准入，但 [Test 52665923416](https://github.com/LegspCpd/lc/actions/runs/52665923416)
   仍失败，特别是 QUIC 等不到 Accepted。调查确认旧探针只在客户端写完
   Finished 后立即关闭会话，服务端可能尚未读到并完成准入；单纯轮询服务端
   内部计数并不能使探针真正证明双向认证。失败验收与依赖跳过保持原样记录，
   没有通过放宽断言宣传已通过。
3. `e9aba5c` 加入认证 `PING` / `PONG`，把成功条件改为真实服务器响应，
   重写探针并增协议负例/缓冲测试；上述最终托管流水线全部通过。

### 文档基线与公开交付

文档更新见 `docs/PROBE.md`、`docs/PROTOCOL.md`、`docs/FLEET.md`、
`docs/LC_VNEXT.md` 与 `README.md`。文档提交
`2f0f876ac524410aaeb80317ce10cac3a5fcd1d0`（父提交 `e9aba5c`）的
[Test 52667947776](https://github.com/LegspCpd/lc/actions/runs/52667947776)
**3/3 成功**，[Build 52667947741](https://github.com/LegspCpd/lc/actions/runs/52667947741)
**18/18 成功**；自动触发的
[Acceptance and Release 52668127323](https://github.com/LegspCpd/lc/actions/runs/52668127323)
中暂存产物校验、默认安装 Chromium、普通用户 rootless 安装 Chromium 全部
成功（`1 passed (22.5s)` / `1 passed (21.6s)`），并完成两档清理；三个仅
推送 `main` 不执行的发布/公网复验 job 按设计跳过。没有把本地静态检查替代
远端结果。

### 正式标签与公开产物

在上述全绿文档基线提交上创建并推送经过托管验证的正式标签 `v2.18.0`
（附注标签对象 `ee143e40637b77eebcbe795505a7f032b40ab05b`）：

- [标签 Test 52668588175](https://github.com/LegspCpd/lc/actions/runs/52668588175)
  **3/3 成功**；[标签 Build 52668588160](https://github.com/LegspCpd/lc/actions/runs/52668588160)
  **18/18 成功**，含 Dashboard 与 17 个 Go 目标。
- [Acceptance and Release 52668775961](https://github.com/LegspCpd/lc/actions/runs/52668775961)
  **6/6 作业成功**：核验远端测试与暂存归档、默认安装真实 Chromium、无 root
  安装真实 Chromium、发布标签资产、从已发布公开 Release 下载并冒烟默认安装、
  从公开 Release 下载并冒烟无 root 安装。两档发布前浏览器场景分别
  `1 passed (26.0s)` / `1 passed (26.3s)`，均完成清理；发布后的两次公开下载
  安装验收也均成功。
- [公开 Release](https://github.com/LegspCpd/lc/releases/tag/v2.18.0) 已发布且
  非草稿/非预发布，共 **36 个资产**：17 个平台归档、17 个独立 `.sha256`、
  `SHA256SUMS` 与 `install.sh`。其中本轮在下载目录额外核对
  `lc-linux-amd64.tar.gz`（16,084,285 字节）实际 SHA-256
  `a5bcbc9a34dcf66a8bfc660a200d7dd333f03dfe45bee36082b282c3b5fff851`
  与清单、独立摘要文件和 GitHub Release API 的 `sha256:` digest 一致；
  `install.sh`（7,862 字节）实际摘要
  `55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`
  与 API digest 一致。本机没有执行下载的 Linux 二进制，也没有逐一重新下载
  全部 36 个资产；实际安装与两档运行证据来自上述托管作业。平台支持范围仍是
  Linux 与静态交叉编译的 Android，新增探针不改变这一点。
