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

待 GitHub Actions 托管运行结果回填。

### 正式标签与公开产物

正式标签与公开资产证据待发布后回填。
