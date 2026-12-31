# lc v2.50.1 — 修复发布归档成员上限导致的旧客户端自更新失败

发布日期：2027-01-01。`v2.50.1` 是 `v2.50.0` 的维护补丁，
不新增协议、配置字段、面板控件或发布资产种类。登录结果审计的功能、用法与
边界仍见 [v2.50.0 发布说明](RELEASE_v2.50.0.md)。

## 修复的问题

`v2.50.0` 的候选与正式标签上的单元/构建/真实 Chromium 作业通过，发布作业
也创建了公开 Release；但正式验收的公开下载默认安装自更新作业失败：脚本先
用公开的 `v2.6.0` 初始化隔离目标目录，再由刚安装的 `v2.50.0` 二进制执行
`lc update -version v2.50.0 -force -bin-dir …`，从正式 Release 读取归档时报
`lc: error: release archive has too many entries`。

该版 Linux amd64 归档实际有 65 个 tar 成员：2 个目录、`lc`/`lcd`/`lc-user`
3 个可执行文件、60 个普通文件。普通文件包含 `LICENSE`、`README.md` 与
`docs/*.md` 共 58 个文档，其中 42 个是历史 `RELEASE_*.md`。此前
`internal/selfupdate/update.go` 的 `maxArchiveEntries` 为 64；打包脚本每版
复制 `docs/*.md` 全目录，历史发布说明持续累积后首次越过这个固定上限。
摘要、大小与路径校验没有失败，失败的是旧安装读取新归档时的成员数量预算。

## 修复内容

- `internal/selfupdate/update.go` 将 `maxArchiveEntries` 从 64 提高到 512，
  为运维手册增长留出余量；元数据 4 MiB、摘要 64 KiB、归档 160 MiB、单二进制
  96 MiB、解包总量 256 MiB 和仅提取根目录下普通 `lc`/`lcd` 的约束均不变。
- `internal/selfupdate/update_test.go` 抽出可生成附加文档成员的归档夹具，
  新增 `TestExtractBinariesArchiveEntryCeiling`：恰好 512 个成员的归档可以
  提取并核对两个二进制内容，513 个成员在超过上限时返回
  `release archive has too many entries`。测试在 GitHub 托管 Linux runner 的
  常规测试和竞态作业中执行，本机不做 Go 构建或测试。
- `scripts/package-release.sh` 不再把全部历史发布说明装入归档：`docs/*.md`
  中跳过 `RELEASE_*.md`，只附加与本次打包 `VERSION` 精确对应的
  `docs/RELEASE_${VERSION}.md`（若存在）；普通运维手册照常保留。每生成一个
  归档便统计 tar 成员，超过 64 项即让打包失败，而不是发布一个旧更新器读不了
  的归档。这样，仍运行 `v2.50.0` 自更新器的安装也能读取新的补丁归档；新读取端
  的 512 项只是增长余量，不是公开归档的目标大小。
- 同步 `README.md`、`docs/LC_VNEXT.md`、`docs/DEPLOYMENT_SMOKE.md` 与本说明；
  `docs/RELEASE_v2.50.0.md` 回填真实候选、正式标签、公开发布与失败证据，
  不把失败运行写成成功。

## 兼容与回退边界

- 这是更新客户端对发布归档布局的修复，不是 LC-1、传输、面板、认证、审计或
  打包压缩算法的新版本。配置字段与默认值、客户端 bundle、CLI 接口、`lc://` /
  `lc1://` 链接、安装器与资产种类均不变，不需要迁移数据目录或重新生成身份。
- 已公开的 `v2.50.0` 标签、归档与发布说明不移动、不覆盖；其 Release 保留为
  历史。补丁经完整候选与正式验收、公开下载核验后才作为最新稳定版。
- 新发布的归档只带当前版本发布说明；历史发布说明留在仓库与 GitHub Releases
  页面。这减少的是归档中的文档副本，不删除仓库历史或在线发布记录。
- 读取端仍是有界流式提取：更多成员不等于允许无限条目、更大二进制或更大解包
  总量。摘要校验、候选版本验证、逐文件替换与失败回滚边界没有放宽。此修复不
  证明任何公网分发、GitHub 账号或供应链攻击面已经消除。

## 候选与正式证据

修复提交为 `d4b8420747f250ecd7d3961938342fc0ea51d61c`
（`fix(release): keep archives readable by older self-updaters`），其 `main`
候选运行全部成功（以下时间为北京时间）：

- [Test 53017126190](https://github.com/LegspCpd/lc/actions/runs/53017126190)
  于 02:28:44–02:31:03 完成，三个作业成功：Dashboard（typecheck + Vite）、
  Test（Linux amd64）与 Race/格式化/shell/浏览器测试语法；常规测试与竞态
  作业编译并运行全部既有 Go 测试及新增
  `TestExtractBinariesArchiveEntryCeiling`。
- [Build 53017126229](https://github.com/LegspCpd/lc/actions/runs/53017126229)
  于 02:28:44–02:30:05 完成，18 个作业全部成功。
- [Acceptance and Release 53017315745](https://github.com/LegspCpd/lc/actions/runs/53017315745)
  于 02:30:07–02:33:37 完成暂存产物核验与默认/rootless 两档真实 Chromium
  验收，三个适用作业成功；发布与两档公开下载冒烟共三个作业因 `main`
  非标签运行按设计跳过。打包阶段记录 `Packaged v0.0.0-edge.252: 36`，
  amd64 归档摘要校验 `OK`。

本地只执行 `gofmt`、`sh -n scripts/package-release.sh`、`git diff --check`
等静态检查；编译、测试、竞态检测、构建、安装、真实 Chromium 与公开下载
证据均来自 GitHub Actions。

### 正式标签与公开产物

附注标签 `v2.50.1`（标签对象
`6b638cab8fc8a0f1a44c8e0dd7d4acf5a7cb0638`）指向上述提交
`d4b8420747f250ecd7d3961938342fc0ea51d61c`。正式运行全部成功：

- [Test 53017961399](https://github.com/LegspCpd/lc/actions/runs/53017961399)
  三个作业全部成功：Dashboard（02:34:37–02:34:48）、Linux amd64 测试
  （02:34:50–02:35:45）与 Race/格式化/shell/浏览器测试语法
  （02:34:51–02:36:24）。
- [Build 53017961397](https://github.com/LegspCpd/lc/actions/runs/53017961397)
  于 02:34:35–02:35:52 完成，18 个作业全部成功。
- [Acceptance and Release 53018150275](https://github.com/LegspCpd/lc/actions/runs/53018150275)
  于 02:35:54–02:52:06 完成，六个作业全部成功：

| 作业 | 北京时间 | 验证内容 |
| --- | --- | --- |
| Verify tests and stage artifacts | 02:35:56–02:37:13 | 核对测试、打包并校验暂存产物，`Packaged v2.50.1: 36` |
| Default install + real Chromium acceptance | 02:37:15–02:38:55 | 默认安装与真实 Chromium，`4 passed (43.9s)` |
| Rootless user install + real Chromium acceptance | 02:37:15–02:38:53 | rootless 安装与真实 Chromium，`4 passed (45.4s)` |
| Publish tagged release assets | 02:39:01–02:51:40 | 创建公开 Release 并上传正式资产 |
| Download published Linux release and smoke-test install | 02:51:42–02:52:05 | 从公开 Release 安装、systemd 健康、自更新并清理 |
| Download published Linux release and smoke-test rootless install | 02:51:42–02:51:48 | 无 sudo 公开下载、校验、启动并卸载 |

两档安装验收的暂存 `lc-linux-amd64.tar.gz` 摘要均为
`687b3aec147445c21996dbf351423de133694394a4a6244db4fa682a3ec7833f`，与
公开归档一致。公开下载默认安装作业先由安装器装入 `v2.50.1`，日志确认
`lc is up to date (v2.50.1; checked v2.50.1)`，随后对以 `v2.6.0` 初始化的
隔离目录执行公开 Release 自更新，报告
`updated lc and lcd to v2.50.1; restart any running lcd service to use the new binaries`，
最终输出 `Verified published v2.50.1: pinned binaries, first install, systemd
startup, loopback auth boundary, health, idempotent redeploy and public-release
self-update.`；rootless 作业输出 `Verified published v2.50.1 without root:
public download, checksum, rootless startup, profile/version health, auth
boundary and cleanup.`。

公开 Release [lc v2.50.1](https://github.com/LegspCpd/lc/releases/tag/v2.50.1)
（ID `505725728`，node `RE_kwDOWlC9dM4eJMMg`）于北京时间 02:51:38 发布
（`published_at` `2026-12-31T18:51:38Z`），非草稿、非预发布；GitHub
`releases/latest` 此时返回 `v2.50.1`。API 报告 **36 个资产、271233276 字节**，
全部带 `sha256:` 摘要。已从公开 Release 下载全部 36 个文件到隔离目录独立
复算：本地 SHA-256 与 API `digest` 及大小逐项一致，36/36 无缺失、零不匹配；
`SHA256SUMS` 的 17 条归档记录和 17 个独立 `.sha256` 均与 API 摘要一致；
17 个归档均可读取，根目录与归档名匹配，每个都含 `lc`、`lcd`、Linux 的
`lc-user`、`LICENSE`、`README.md` 与 `docs/RELEASE_v2.50.1.md`，不含历史
`RELEASE_*.md`。各归档成员数为 **23–24 项**（`lc-linux-amd64.tar.gz` 为
24 项），全部不高于旧读取端的 64 项上限。作为定位值，公开
`lc-linux-amd64.tar.gz`（16669114 字节）SHA-256 是
`687b3aec147445c21996dbf351423de133694394a4a6244db4fa682a3ec7833f`，
`install.sh`（7862 字节）是
`55710246dd2ce5002f4ea817853529866b2d0c2b54584af08ba059def0c6e332`，
`SHA256SUMS`（1506 字节）是
`570f1b71999451fe2beb604ee1a441abd38961349ec5e720459b378de61e35ed`。

这些证据确认本版读取端上限修复、回归、构建、两档安装与真实 Chromium、
公开下载、自更新和独立资产校验通过。公开下载作业中的自更新由刚安装的
`v2.50.1` 二进制执行；仍运行 `v2.50.0` 的安装可读取新归档的兼容性依据，是
两者使用同一提取路径且实际公开归档仅 23–24 个成员、低于其 64 项上限，本轮
没有在 CI 中直接以 `v2.50.0` 旧二进制再做一次端到端升级演练。归档条目减少
与读取上限提高也不是公网分发、GitHub 账号或供应链安全的证明。
