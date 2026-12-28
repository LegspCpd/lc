# 发布安装、冒烟与证据边界

本文记录 `lc` 的公开发布验证方式，以及某次流水线实际证明了什么、没有证明
什么。执行环境始终是 GitHub Actions 的一次性 Linux runner，不在维护者本机
构建或运行目标二进制。定义见 [.github/workflows/ci.yml](../.github/workflows/ci.yml)，
安装器与服务化设计见 [DEPLOYMENT.md](DEPLOYMENT.md)。

## 1. 每次提交/标签先过哪些门

- `webui`：Node 22、锁定依赖 `npm ci`、TypeScript 类型检查与 Vite 构建，上传内嵌资源。
- `test-native`：Ubuntu Linux amd64、Go 1.24.x；`go vet ./...` 与完整单元/回环集成测试。
- `race-and-format`：`gofmt`、`go test -race`、`sh -n` 安装/部署/打包脚本、
  `bash -n scripts/verify-release-deploy.sh`，以及记录层微基准观测。
- `deploy-smoke`：在一次性 Ubuntu runner 上运行仓库当前 `scripts/deploy.sh`，
  安装当时公开的 `latest` Release 到隔离服务名、路径与端口，验证首次安装与
  第二次部署，然后清理 unit、用户/组、目录与 systemd 状态。标签构建在发布新
  Release 之前运行此作业，因此它验证的是部署脚本对当时 `latest` 的行为，
  **不能独自证明新标签的二进制经过 systemd 验证**。
- `compile-matrix`：17 个组合只交叉编译 `lc`、`lcd` 与测试二进制，不执行产物。
  13 个 Linux 目标 `CGO_ENABLED=0`；Android 使用 Ubuntu runner 的 NDK clang、
  API 24、`CGO_ENABLED=1` 外部链接，四个 ABI 为 `arm64/arm/amd64/386`。

## 2. 标签的打包与发布

只有推送 `v*` 标签时 `publish` 才运行，并依赖原生测试、竞态/格式/脚本检查与
全部编译矩阵成功。它打包 17 个 `lc-<os>-<arch>.tar.gz`、17 个同名独立
`.sha256` 和一个汇总 `SHA256SUMS`，共 35 个资产。归档包含 `lc`、`lcd`、
`README.md`、`LICENSE` 与 `docs/*.md`；脚本不进入归档，安装器从仓库获取。
含连字符后缀（如 `-rc.1`）的标签按 prerelease 发布，正式标签更新 `latest`。

`release-verify` 在发布后运行，使用公开资产而不是构建目录里的暂存文件：

1. 把该标签安装到临时目录。Linux 执行 `lc version` / `lcd -version` 与标签比对。
2. Android 只核对两个二进制的归档内容、`go version -m` 的
   `GOOS=android`、`GOARCH`、`CGO_ENABLED=1`，并以字符串核对嵌入的版本/提交；
   NDK 外部链接不保留 `-ldflags` 的常规 Go 构建信息。**不启动** Android 文件。
3. `v2.2.1` 起，Linux 行还会调用 `scripts/verify-release-deploy.sh`，由真实
   systemd 安装该标签的公开 Linux amd64 归档。脚本以 root 运行但只操作专用
   `lc-release-smoke` 服务、`/opt/lc-release-smoke/bin`、`/var/lib/lc-release-smoke`、
   `/etc/lc-release-smoke/lc.env` 和对应 systemd unit。

## 3. 精确版本的 systemd 冒烟断言

该脚本固定 `LC_VERSION` 为触发流水线的标签，经仓库的 `scripts/deploy.sh`、再由
该脚本下载的 release 安装器与公开 `SHA256SUMS` 校验并安装。首次部署后断言：

- `systemctl is-active lc-release-smoke.service` 为 `active`；
- `lc version` 与 `lcd -version` 都包含精确的 `lc`/`lcd <标签>`；
- `ExecStart` 指向隔离目录中的 `lcd`，unit 只有
  `AmbientCapabilities=CAP_NET_BIND_SERVICE` 与相同 bounding 能力；
- 环境文件保留初次传入的 `LC_HOST=localhost`；
- 回环管理面的 `/api/health` 含 `"status":"ok"`，未登录 `/api/overview` 为 HTTP 401。

随后以不同的 `LC_HOST=must-not-overwrite.invalid` 触发第二次部署，再次检查版本、
服务与健康；同时比较 `panel.json`、`server.json`、`server.key`、`fullchain.pem`
和 `privkey.pem` 的 SHA-256 清单，必须与第一次完全相同。这验证的是升级不覆盖
面板状态、服务身份与证书，不是密码复杂度、证书信任或抗攻击测试。退出时无论
成功失败都停止并禁用该隔离服务、删除其文件和账户并重载 systemd；失败时打印
unit 日志和状态辅助诊断。

## 4. 已归档的公开运行

### v2.2.1

- 标签为带说明的标签对象 `55828ddab6db85c824f65e1c6f5d0478c23c5e02`，指向提交
  `20d27264edfe45b8b9e764cf3065ecb5a2a60b51`。
- Release：<https://github.com/LegspCpd/lc/releases/tag/v2.2.1>，2026-12-28
  `17:36:38Z`（2026-12-29 01:36:38，Asia/Shanghai）公开，非 draft、非 prerelease，
  当时仓库的 `latest` 指向它。17 个平台归档、17 个独立摘要与一个汇总摘要均已上传。
- 工作流运行：[CI run 52348788536](https://github.com/LegspCpd/lc/actions/runs/52348788536)，
  事件 `push` 标签，结论 `success`，**24/24 个作业成功**。Android 四 ABI 仍只编译/
  静态检验，运行执行仍仅发生在 GitHub 的 Linux amd64 runner。
- 精确版本部署证据：作业 `Published install smoke (linux/amd64)` 的日志显示
  `Installing lc v2.2.1 into /opt/lc-release-smoke/bin...`，实际启动专用 systemd
  unit 并以 `LC_HOST=must-not-overwrite.invalid` 再次部署；两次打印的版本均为
  `lc v2.2.1 (20d27264edfe45b8b9e764cf3065ecb5a2a60b51, ...)` 与对应的 `lcd v2.2.1`，
  最终脚本输出 `Verified published v2.2.1: pinned binaries, first install, systemd
  startup, loopback auth boundary, health and idempotent redeploy.`。这是发布后的
  public release 资产经过真实 systemd 的首次安装与幂等重部署，而非仅运行版本命令。
- 限制仍是第 5 节所述：Android 未真机执行，非 amd64 Linux 目标仅交叉编译，
  没有外网/第三方抗审查或性能测量；文档调研本身不改变线协议。

### v2.2.0

- 标签提交：`f237236d739fe2a28b9ec8cb7e02efd0a5858dbc`。
- Release：<https://github.com/LegspCpd/lc/releases/tag/v2.2.0>，2026-12-28
  `17:21:04Z`（2026-12-29 01:21:04，Asia/Shanghai）公开，非 draft、非 prerelease，
  35 个资产。
- 工作流运行：[CI run 52345995867](https://github.com/LegspCpd/lc/actions/runs/52345995867)，
  事件 `push` 标签，结论 `success`，**24/24 个作业成功**。构成为：1 个 Web 构建、
  1 个原生测试、1 个竞态/格式/脚本检查、1 个 systemd 部署冒烟、17 个编译矩阵、
  1 个打包发布、2 个发布后安装验证（Linux amd64 实机执行版本命令；Android
  amd64 仅静态检验）。
- 解释：这次运行的 `deploy-smoke` 在发布之前使用 `latest`，发布后 Linux 安装
  验证只执行了版本命令；因此 `v2.2.0` 资产本身没有在该次运行中做精确标签的
  systemd 部署。`v2.2.1` 新增的发布后固定标签步骤补上了这条证据。

## 5. 能说与不能说

可以说：通过自动化的 Linux amd64 原生测试/竞态检查、17 目标编译打包、公开归档
摘要校验与版本可见性检查；部署脚本在 Ubuntu runner 的真实 systemd 上通过首次
安装、回环管理面边界与幂等重部署。不能据此推断其他发行版/CInit、容器、云镜像、
真实公网入口或所有 Android 设备已经真机运行通过，也不能推断协议抗封锁或性能。
这些结论属于未来在相应环境取得的证据，不能由本次绿色流水线代替。
