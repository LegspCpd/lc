# lc v2.13.1 — 自更新元数据的可选认证补丁

`v2.13.1` 是 `v2.13.0` 的公开分发可用性补丁。它保留全部 Linux 与 Android
发布档、LC-1 协议、配置格式和实验性 QUIC 包信封行为，没有新增传输能力。

## 修复内容

- `v2.13.0` 的构建、两档浏览器和资产发布成功，但标签验收中默认公网安装后的
  自更新复验两次在读取 Release 元数据时收到 HTTP 403，导致整条验收未全绿。
  `v2.13.1` 允许调用者通过环境提供可选 GitHub 凭据，以认证官方 API 的元数据
  请求。这个改动不撤回或重写已发布的 `v2.13.0`，也不把当时失败的运行改成成功。
- 默认官方 API 下，`lc update` 与 `lc update -check` 依次选取
  `LC_UPDATE_TOKEN`、`GITHUB_TOKEN`、`GH_TOKEN` 中首个去首尾空白后非空的
  值，作为 `Authorization: Bearer` 只发送给 `releases/latest` 或
  `releases/tags/<tag>` 元数据请求。变量全空时仍是匿名请求；显式传入
  `-api-base` 时不读取环境令牌，避免把宿主凭据带给测试或镜像端点。
- 归档和摘要下载仍匿名请求，不携带该头；令牌不写入配置、状态目录、输出或
  错误文本。含 CR/LF 的凭据在发出请求前拒绝。HTTP 403/429 的错误现在提示
  可能是 API 限流或访问拒绝，并说明可选令牌或稍后重试；不会打印凭据。
- 令牌由用户或 CI 提供。补丁不会绕过配额、获取额外权限或保证匿名下载始终
  可用；无有效凭据、权限不足或持续限流时仍在下载/替换之前安全失败。它也不能
  改变已安装的旧 `v2.13.0` 进程：旧二进制并不读取这些变量。受影响的用户需
  等匿名额度恢复后升级、用安装器/经核对的归档重装 `v2.13.1`，或由运维以
  受控方式提供新二进制；以后由 `v2.13.1` 发起的更新才可使用环境认证。

## 验证与边界

远程 Test 新增回环断言：凭据去空白后只进入元数据请求，归档与摘要请求没有
`Authorization`；匿名检查不发送认证头；403 指引不含测试令牌；CLI 验证环境变量
优先级、空白回退和自定义 API 不继承宿主凭据。原有的版本比较、摘要篡改拒绝、
候选失败不触碰安装、正常替换及第二文件替换失败回滚断言继续执行。

提交 `cfde96155b6af8e1810ad6330d56bd19a95664dc` 的主分支
[Test 52625200207](https://github.com/LegspCpd/lc/actions/runs/52625200207)
3/3 成功，含 Linux amd64 单元/回环集成与 vet、竞态/格式/脚本校验和 Dashboard
构建；[Build 52625200314](https://github.com/LegspCpd/lc/actions/runs/52625200314)
18/18 成功，即 Web 构建、13 个 Linux 目标和 4 个 Android ABI。
[Acceptance and Release 52625411691](https://github.com/LegspCpd/lc/actions/runs/52625411691)
的暂存、默认 systemd 安装真实 Chromium 与 rootless 真实 Chromium 均成功；
发布与公开下载作业因 `main` push 按设计跳过，没有提前发布。

正式标签完成发布：Test 3/3、Build 18/18，Acceptance and Release 在首次尝试
即 6/6 全绿，包含两档真实 Chromium、公网下载安装和清理。发布后从公网下载
的摘要与 GitHub 资产记录逐项一致，两档公开安装冒烟均成功，其中默认档实际
完成了从旧种子升级到 `v2.13.1` 的自更新。完整运行编号、耗时、哈希和日志
边界已归档到 [DEPLOYMENT_SMOKE.md](DEPLOYMENT_SMOKE.md)。真实运行仍仅限
Ubuntu 24.04 amd64 runner；其他 Linux 目标与 Android 四 ABI 只编译、归档和
静态校验。新增测试使用本地 HTTP 回环，不冒充真实 GitHub 的配额保证。
