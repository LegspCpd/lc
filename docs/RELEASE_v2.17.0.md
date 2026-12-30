# lc v2.17.0：lc 私有离线多节点订阅包（实验性）

`v2.17.0` 增加 `lc subscription export` 与 `lc subscription import`：把
`fleet.json` 中启用节点的完整私有 `lc://` 链接离线打包，或把包导入全新目录，
生成可交给 `lc fleet` 的 `fleet.json` 及 `node-NN` 子配置。它填补的是优先级 3
中“lc 自有链接包”的一小块，不是第三方订阅兼容、在线订阅服务、主动测速或
新的传输/安全证明。

> 导出文件含客户端私钥，可能含私有 CA。`plain` 与标准 `base64` 都只是编码，
> **不是加密、访问控制、签名或远程撤销**。不要把有能力的客户端凭据提交到
> 仓库或发到聊天、工单中。格式、威胁边界与恢复方法见
> [SUBSCRIPTIONS.md](SUBSCRIPTIONS.md)。

## 使用与实现

```sh
# 默认标准 base64；-out 必须是不存在的新路径
lc subscription export -config /secure/fleet.json -out /secure/fleet-pack.txt

# 每行一条完整 lc://（读取也接受 lc1://）；同样拒绝覆盖已有文件
lc subscription export -config /secure/fleet.json \
  -out /secure/fleet-links.txt -format plain

# 导入到尚不存在的目录；只写配置，不启动监听器
lc subscription import -file /secure/fleet-pack.txt -dir /secure/imported \
  -listen 127.0.0.1:1080

# 核对生成结果后，才自行启动本地 fleet 入口
lc fleet -config /secure/imported/fleet.json
```

实现位于 `internal/lc/subscription.go`、CLI 入口与参数解析位于
`cmd/lc/main.go`，合成与本地文件系统测试位于
`internal/lc/subscription_test.go`。发布说明中的命令是使用示例，不是对真实
订阅或公网节点的测速报告。

### 导出

- 仅读取 `fleet.json` 中 `disabled` 不为真的节点，保持顺序，并用 fleet
  节点名生成链接；禁用条目的路径不会被打开。每个链接复用 `lc link` 的
  真实导入格式和校验，不修改磁盘上的原配置，也不返回部分包。
- `plain` 为每行一个完整链接、LF 结尾；`base64` 为整段 plain 字节串的标准
  带填充编码加 LF。读取时支持无填充标准 base64 及 ASCII 空白折行，拒绝
  URL-safe 等其它字母表、坏数据、非法链接及超过 16 个节点。
- 导出以排他方式新建 `0600` 文件并同步；已有路径（含符号链接）、写入失败
  不覆盖原文件，写入/同步/关闭失败移除本次创建的路径。成功消息只打印输出
  路径，不打印私钥或链接。

### 导入

- 文件最多读取 12 MiB，解码文本最多 8 MiB。目标目录必须不存在、父目录必须
  存在；在父目录的 `0700` 私有 staging 目录写入 `node-01`、`node-02`……
  及其按需的 `client.json`、`client.key`、`ca.pem`，再写
  `fleet.json`。
- 复用 `ImportShareLink` 逐节点校验并保留身份、私钥、可选私有 CA 与规范化
  传输设置。新 fleet 默认 `priority`、冷却 30 秒、关闭恢复探测，不继承导出
  方的均衡或恢复策略，也不继承导出的 fleet 前端监听设置。
- 全部写入并规范化成功才把暂存目录一次重命名为目标。普通校验/写入错误会
  回收 staging，不留目标或已写节点；重复节点名、坏第二行、空监听地址等都会
  在提交前拒绝。强杀或掉电仍可能留下隐藏 `.lc-subscription-*` 目录，确认无
  导入进程后应安全清理，详见 [SUBSCRIPTIONS.md](SUBSCRIPTIONS.md)。

本版不改线协议、服务器、旧客户端、旧 fleet、面板配置或已有安装方式。新功能
只有 CLI/Go API，没有在线 URL、定时刷新、远程拉取、到期/撤销、第三方格式，
也没有新增面板页面；`base64` 不能用来安全传输私钥。

## 托管验证

Go 编译/单测、竞态检查、交叉构建、真实 Linux 安装与 Chromium 验收全部只在
GitHub Actions 执行。本机只做静态格式/差异/脚本语法检查与下载后的摘要核对，
没有在 Windows 本机构建或运行 Go 二进制。

### 功能提交与文档基线

1. 功能提交 `5083483` 的首轮托管测试全绿：
   [Test 52659934627](https://github.com/LegspCpd/lc/actions/runs/52659934627)
   的 Dashboard 类型检查/Vite、Linux amd64 单测/回环、竞态/格式/shell/浏览器
   脚本检查 **3/3 成功**；包 `internal/lc` 普通测试通过，新增订阅测试已在其中
   编译执行。 [Build 52659934766](https://github.com/LegspCpd/lc/actions/runs/52659934766)
   **18/18 成功**，包含 dashboard 与 17 个 Go 目标。
   [Acceptance and Release 52660150947](https://github.com/LegspCpd/lc/actions/runs/52660150947)
   的暂存校验、默认安装 + 真实 Chromium、无 root 安装 + 真实 Chromium 均
   首轮成功。main 推送不发布资产，发布与公开下载冒烟按设计跳过。
2. 使用说明、路线图与格式文档在 `e5d39de`（父提交 `5083483`）落盘。
   [Test 52660569564](https://github.com/LegspCpd/lc/actions/runs/52660569564)
   **3/3 成功**，[Build 52660569651](https://github.com/LegspCpd/lc/actions/runs/52660569651)
   **18/18 成功**。其自动触发
   [Acceptance 52660763167](https://github.com/LegspCpd/lc/actions/runs/52660763167)
   **首轮成功**：默认档浏览器 `1 passed (25.2s)`，无 root 档
   `1 passed (22.8s)`；暂存构建成功，main 的发布/公开冒烟照例跳过。日志
   `.tmp/v217-final-acceptance.log`、`.tmp/v217-final-162968747335.log`、
   `.tmp/v217-final-162968747236.log`。

上面的真实浏览器回归验证既有安装和面板在包含新命令的构建上继续工作，**没有**
点击或执行新增 `lc subscription` 子命令。新功能的托管证据是 `internal/lc` 中
四个 Go 测试函数及其子用例：真实文件权限和排他创建、两节点含私有 CA 的
plain/base64 往返、禁用坏路径跳过、导入身份/默认策略核对、重导入不破坏已有
目录、staging 写入第一节点后在第二节点失败的回滚，以及畸形输入/资源上限。
没有以本机 Go 测试结果或未经执行的浏览器场景补足证据。

### 正式标签基线

在绿色 `e5d39de` 上创建并推送 annotated tag `v2.17.0`；标签对象为
`53dca8243858c1472c7720ecac387f0506897dd9`，指向完整提交
`e5d39dec3afe767426274a33bb7e80a8533d80d3`。

- 标签 [Test 52661298005](https://github.com/LegspCpd/lc/actions/runs/52661298005)
  **3/3 成功**：Dashboard；Linux amd64 单元/回环测试（`internal/lc` 普通模式
  `ok`，2.549s）；竞态/格式/shell/浏览器测试语法（`internal/lc -race` `ok`，
  4.462s，记录层 benchmark smoke `ok`，0.861s）。
- 标签 [Build 52661297996](https://github.com/LegspCpd/lc/actions/runs/52661297996)
  **18/18 成功**：Dashboard、13 个 Linux 目标和 4 个 Android ABI。Android
  仅交叉编译，没有真机执行声明；没有 Windows 目标。
- 标签 [Acceptance and Release 52661473593](https://github.com/LegspCpd/lc/actions/runs/52661473593)
  **6/6 成功**：测试门禁及暂存、默认档真实 Chromium `1 passed (24.3s)`、
  无 root 档真实 Chromium `1 passed (27.6s)`、草稿资产发布、两档从公开
  Release 下载的 Linux 安装冒烟。日志 `.tmp/v217-tag-acceptance.log`、
  `.tmp/v217-tag-test.log`、`.tmp/v217-tag-162971289597.log`、
  `.tmp/v217-tag-162971289764.log`、`.tmp/v217-tag-162972255988.log`、
  `.tmp/v217-tag-162972255514.log`；构建计数
  `.tmp/v217-tag-build-summary.json`。

## 公开 Release 与独立摘要核对

- [公开 Release v2.17.0](https://github.com/LegspCpd/lc/releases/tag/v2.17.0)
  已非草稿、非预发布；数值 Release ID `503317107`，UTC
  `2026-12-30T02:20:22Z` 发布，资产 **36 项**：17 个 Linux/Android
  `.tar.gz`、对应 17 个 `.sha256` 边车、`install.sh` 与汇总 `SHA256SUMS`。
  Releases API 元数据保存在 `.tmp/v217-release.json`。
- 默认档公开安装冒烟日志确认 `lc-linux-amd64.tar.gz: OK` 及
  `Verified published v2.17.0: pinned binaries, first install, systemd startup,
  loopback auth boundary, health, idempotent redeploy and public-release
  self-update.`。无 root 档确认公开下载校验、用户态启动、profile/version
  健康、认证边界与卸载清理，并输出 `Verified published v2.17.0 without
  root`。冒烟报告二进制版本为
  `lc v2.17.0 (e5d39dec3afe767426274a33bb7e80a8533d80d3, built
  2026-12-30T02:16:21Z, go1.24.13)`。
- 本机另行从公开 Release 下载 `lc-linux-amd64.tar.gz`、它的 `.sha256`
  与 `SHA256SUMS`，产物 16,046,416 字节；独立实算 SHA-256 为
  `796da37f909b049f763992de3915744abc23f1a7c9da8cdb13f883b66f15978f`。
  它与边车、`SHA256SUMS` 的校验（`lc-linux-amd64.tar.gz: OK`）以及 Releases
  API 服务端 `digest` 一致。证据 `.tmp/v217-public-sha256.txt`、
  `.tmp/public-v217/`。

这些证据证明该标签的托管测试、构建、两档真实安装/浏览器回归和公开 Linux
amd64 产物下载链成功；不证明 Android 运行时、第三方订阅互操作、公网节点
连通性、抗封锁或大流量性能。实验边界仍按 [LC_VNEXT.md](LC_VNEXT.md)
与 [SUBSCRIPTIONS.md](SUBSCRIPTIONS.md) 记录，未完成项没有因本版发布而关闭。

## 兼容、限制与后续

旧配置无需升级；新导入只写新目录。已有 fleet 可随时导出，导出不改变其策略；
导入方得到独立的默认策略副本。删除/停用原节点不会撤销已经导出的私钥；需要
时应在服务器侧轮换身份。大包性能、百万节点、跨平台 GUI、在线订阅托管与
远程撤销均未声称实现或实测。后续工作仍按长期清单分批推进：先做可取消、
可验证的真实网络探测基础，再考虑主动测速/故障转移等有实际证据的增量，而
不是把离线包称作在线订阅或第三方兼容。
