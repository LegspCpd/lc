# lc — LC-1 加密中继

[![CI](https://github.com/LegspCpd/lc/actions/workflows/ci.yml/badge.svg)](https://github.com/LegspCpd/lc/actions/workflows/ci.yml)

`lc` 是一个零第三方依赖的 Go 实验性代理实现：客户端在本地提供 SOCKS5，经由
TLS 1.3 + HTTP/2 到达中继，再在一条经过双向认证的加密会话里复用多条 TCP 流和
UDP 关联。它解决的是“如何把传输、身份认证、流复用和失败语义做成一个可测试的
最小完整系统”，不声称在抗主动探测或性能上超过 AnyTLS、REALITY、TUIC 等成熟项目。

> 当前为参考实现，尚未经过第三方安全审计，也没有性能基准结论。发布状态和测试
> 结果以 [GitHub Actions](https://github.com/LegspCpd/lc/actions) 和
> [Releases](https://github.com/LegspCpd/lc/releases) 为准。

## 安装

Release 资产是**免安装的单文件可执行档**：归档只包含 `lc` 或 `lc.exe`、许可证和
文档，不包含安装器或运行时依赖。发布由推送 `v*` 标签自动触发，只有原生测试、
竞态测试、格式检查和全部交叉编译均成功后才创建 Release。

### Linux

自动识别架构、下载、校验 SHA-256 并安装到 `~/.local/bin/lc`：

```sh
curl -fsSL https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/install.sh | sh
```

安装到系统目录或指定版本、架构：

```sh
# 安装到 /usr/local/bin；目录需要当前用户可写
curl -fsSL https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/install.sh | sudo env LC_INSTALL_DIR=/usr/local/bin sh

# 固定版本；版本号可以写 v0.1.0 或 0.1.0
curl -fsSL https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/install.sh | env LC_VERSION=v0.1.0 sh

# 显式选择归档架构（amd64/arm64/386/arm/loong64/mips/mipsle/mips64/mips64le/ppc64/ppc64le/riscv64/s390x）
curl -fsSL https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/install.sh | env LC_ARCH=arm64 sh
```

如果 `~/.local/bin` 不在 `PATH`：

```sh
export PATH="$HOME/.local/bin:$PATH"
lc version
```

### Windows

默认安装到 `%LOCALAPPDATA%\lc\bin\lc.exe`。下面的 PowerShell 命令传入
`-AddToPath`，把该目录追加到**当前用户**的 `PATH`（不需要管理员权限）：

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/install.ps1))) -AddToPath
```

固定版本或选择架构：

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/install.ps1))) -Version v0.1.0 -AddToPath
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/install.ps1))) -Arch arm64 -AddToPath
```

重开终端后检查 `lc version`。如需先保存脚本再执行：

```powershell
Invoke-WebRequest https://raw.githubusercontent.com/LegspCpd/lc/main/scripts/install.ps1 -OutFile "$env:TEMP\install-lc.ps1"
powershell -NoProfile -ExecutionPolicy Bypass -File "$env:TEMP\install-lc.ps1" -Version v0.1.0 -AddToPath
```

Windows 安装器只接受已发布的 `amd64`、`arm64`、`386`。Linux 安装器失败时给出非零
退出状态；发布脚本不执行任何目标架构的程序。校验和只能发现下载损坏，资产与校验
和位于同一 Release，不能替代发布渠道的信任或代码签名。

### 手动下载与校验

从 [Releases](https://github.com/LegspCpd/lc/releases/latest) 下载稳定命名的资产：

| 目标 | 归档 |
| --- | --- |
| Linux x86-64 | `lc-linux-amd64.tar.gz` |
| Linux ARM64 | `lc-linux-arm64.tar.gz` |
| Linux x86 | `lc-linux-386.tar.gz` |
| Linux ARMv7（`GOARM=7`） | `lc-linux-arm.tar.gz` |
| Linux LoongArch64 | `lc-linux-loong64.tar.gz` |
| Linux MIPS / MIPS LE | `lc-linux-mips.tar.gz` / `lc-linux-mipsle.tar.gz` |
| Linux MIPS64 / MIPS64 LE | `lc-linux-mips64.tar.gz` / `lc-linux-mips64le.tar.gz` |
| Linux ppc64 / ppc64le / riscv64 / s390x | 对应的 `lc-linux-<arch>.tar.gz` |
| Windows x64 / ARM64 / x86 | `lc-windows-amd64.zip` / `lc-windows-arm64.zip` / `lc-windows-386.zip` |

每个归档旁有 `.sha256`，另有汇总 `SHA256SUMS`。Linux 示例：

```sh
curl -fLO https://github.com/LegspCpd/lc/releases/latest/download/lc-linux-amd64.tar.gz
curl -fLO https://github.com/LegspCpd/lc/releases/latest/download/lc-linux-amd64.tar.gz.sha256
sha256sum -c lc-linux-amd64.tar.gz.sha256
tar -xzf lc-linux-amd64.tar.gz
./lc-linux-amd64/lc version
```

## 快速开始

需要一个真实域名和 CA 签发的证书。`lc init` **不生成** TLS 证书；把证书放到配置
目录后启动。以下 `:443` 需要相应端口权限，实验时可改小端口并同步修改
`server.json` 的 `listen` 与客户端 `server_url`。

```sh
# 1. 生成两套配置、服务器/客户端各一把 Ed25519 密钥；不会覆盖已有文件
lc init -dir ./state -host relay.example.com

# 2. 将 CA 签发的证书按 server.json 中的文件名放到 ./state
#    默认：./state/fullchain.pem 与 ./state/privkey.pem

# 3. 服务器端；配置里的相对路径以 server.json 所在目录为基准
lc server -config ./state/server.json
```

把 `client.json` 与 `client.key` 通过可信通道交给客户端；**不要**把 `server.key`
或 `client.key` 放进仓库/Release。客户端：

```sh
lc client -config ./state/client.json
curl --socks5-hostname 127.0.0.1:1080 https://example.com/
```

客户端 SOCKS5 默认监听 `127.0.0.1:1080`，支持无认证的 CONNECT 与 UDP ASSOCIATE。
它没有用户名密码认证；**不要**把监听地址设为公网接口。UDP 可由支持 SOCKS5 UDP
的客户端使用，`curl` 只用于验证 TCP。需要代理域名解析时使用 `--socks5-hostname`。

## 配置

配置文件是严格 JSON，拒绝未知字段。`init` 为所有私有材料使用 `0600` 权限，目录
使用 `0700`（新建时）。相对文件路径相对配置文件目录解析。

`server.json`：

| 字段 | 含义 |
| --- | --- |
| `listen` | HTTPS 监听地址，默认模板为 `:443` |
| `server_name` | 证书 DNS 名、SNI、票据和内层签名绑定的服务器名 |
| `tls_cert_file` / `tls_key_file` | PEM 证书链与私钥；由 `lc server` 加载 |
| `identity_file` | 服务器 Ed25519 私钥种子（base64，`0600`） |
| `clients` | `客户端ID -> base64 Ed25519 公钥` 允许列表；ID 必须匹配公钥 |
| `cover_upstream` | 可选绝对 `http(s)` URL；未通过认证的请求反代到此上游 |
| `dial_timeout_seconds` | 可选上游 TCP 拨号超时，默认 10 秒 |

`client.json`：

| 字段 | 含义 |
| --- | --- |
| `listen` | 本地 SOCKS5 监听地址，模板默认 `127.0.0.1:1080` |
| `server_url` | 完整外网 URL，模板为 `https://<host>/lc/v1/stream` |
| `server_name` | TLS 校验与证书 SNI 使用的服务器名 |
| `server_public_key` | base64 Ed25519 公钥，固定服务器内层身份 |
| `client_id` | 客户端公钥 SHA-256 的前 16 字节的十六进制 |
| `client_private_key_file` | 客户端 Ed25519 私钥种子（base64，`0600`） |
| `ca_file` | 可选私有 CA PEM；不填时使用系统根证书 |

私有密钥文件是 Ed25519 的 32 字节种子经标准 base64 加换行，不是 PEM/PKCS#8。
`lc init` 同时生成两端配置，部署时请拆分文件；多客户端可通过管理脚本在
`server.json` 的 `clients` 注册各自公钥，或为每组身份运行一次 `init` 后合并允许
列表。一个进程只运行一个服务器或客户端实例；需要多实例时分别启动。

## 设计和边界

- **外网**：真实 HTTPS，TLS 1.3、HTTP/2 强制协商，HTTP/2 单条双向 POST 承载一条
  LC-1 会话；请求/响应正文是长度前缀的 AES-256-GCM 记录。
- **身份**：客户端用短期 Ed25519 票据通过外网检查；双方随后在已保护的 HTTP/2
  流内做 X25519 + 双方 Ed25519 签名握手，密钥确认后开始传输数据。客户端固定
  服务器公钥，服务器固定客户端公钥允许列表；不依赖 CA 来证明内层身份。
- **复用**：一条会话承载多个 TCP 流；每流独立 256 KiB 初始信用窗口，DATA 分块
  不超过 16 KiB，接收方按实际交付量归还信用。OPENED 仅在上游 TCP 已连接或 UDP
  已绑定后发送。
- **UDP**：每个 SOCKS UDP ASSOCIATE 对应一条尽力而为的 UDP 流；保留数据报边界，
  负载大时允许丢弃，不提供可靠性或重传。首个客户端数据报锁定对端 IP:端口，
  不支持 SOCKS FRAG。服务器使用通配 UDP 套接字，因此源地址随每个数据报传回。
- **回落**：无效票据、错误路径/方法使用 cover；未配置 `cover_upstream` 时只有
  简单首页与 404。配置后反向代理其他请求，并移除形如 `LC1 …` 的 Authorization，
  避免把票据转发给上游。默认首页只是占位，不是拟真网站。
- **状态**：票据防重放表位于单进程内存，重启或部署多实例会失去跨实例防重放；
  票据有效期只有 ±90 秒且还受 TLS 保护。
- **不是现成抗审查产品的替代品**：没有 REALITY 式的目标站点借用、没有 uTLS
  浏览器指纹伪装、没有流量时序整形或全链路填充；256 字节分桶只减少长度泄露。
  外层 Rust/Go 实现的原生 TLS 指纹、流量分析、主动探测和抗封锁均未实测。

完整帧格式见 [docs/PROTOCOL.md](docs/PROTOCOL.md)，与 AnyTLS/REALITY、QUIC 系
协议及流量形态的对比研究见 [docs/RESEARCH.md](docs/RESEARCH.md)。

## 开发与 CI/CD

仓库需要 Go 1.24.x。仅用标准库，`go.mod` 没有第三方依赖。

```sh
go vet ./...
go test -count=1 -timeout=180s ./...
go test -race -count=1 -timeout=300s ./...
go build -trimpath -o lc ./cmd/lc
```

本仓库的日常验证由 GitHub Actions 完成：

1. Ubuntu 与 Windows 原生运行 `go vet` 和全部单元/回环集成测试。
2. Ubuntu 额外执行 gofmt 检查与 `-race`；集成测试包含真实 TLS 1.3 + HTTP/2
   `httptest`、SOCKS5 TCP 回显与半关闭、UDP ASSOCIATE 回显。
3. 16 个 GOOS/GOARCH 组合只交叉编译 CLI 与测试二进制，**不执行**交叉二进制；
   测试运行只发生在对应的原生 amd64 runner 上。
4. 推送 `v*` 标签且以上任务全部成功，`publish` 作业打包 16 个归档并创建/更新
   GitHub Release。

```sh
git tag v0.1.0
git push origin v0.1.0
```

## 许可证

[MIT](LICENSE)
