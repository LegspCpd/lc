# 可选的本地 SOCKS5 用户名/密码认证（`v2.23.0`）

`lc client` 和 `lc fleet` 的本地 SOCKS5 入口默认无认证，以保留既有客户端、
脚本和 CONNECT/UDP ASSOCIATE 用法。`v2.23.0` 起可以在各自的 JSON 配置里
显式启用 RFC 1929 用户名/密码认证。这是默认关闭的实验性本机入口保护，不是
新的 LC-1 认证方式、远程访问网关或加密隧道。

## 配置

`client.json` 或 `fleet.json` 顶层新增两个可选、严格解析的字符串字段：

| 字段 | 含义 |
| --- | --- |
| `lc_socks_username` | 可选本地 SOCKS5 用户名；设置密码时必须同时设置 |
| `lc_socks_password` | 可选本地 SOCKS5 密码；设置用户名时必须同时设置 |

两者都省略时仍选择 SOCKS5 无认证方法，不改变已有配置的行为。启用时两者都
必须非空，且各自按**字节数**计算最多 255 个 UTF-8 字节；不是按 Unicode
字符数。只设置一项、空串与另一项搭配、或超过 255 字节都会使配置加载或客户端
构造返回错误，错误文本不回显凭据。配置文件必须继续由部署者限制为 `0600`
或等价权限；口令以普通 JSON 字段保存，没有独立密钥库、环境变量读取或加密
配置文件层。`lc init`、默认模板、面板下载 bundle、`lc://`/`lc1://` 链接和
`lc subscription` 均不会生成或复制这两项本机凭据。

直接客户端示例（只展示相关字段，其余字段保持原配置）：

```json
{
  "listen": "127.0.0.1:1080",
  "lc_socks_username": "local-user",
  "lc_socks_password": "replace-with-a-local-password",
  "server_url": "https://relay.example.test/lc/v1/stream"
}
```

```sh
lc client -config ./state/client.json
curl -U local-user:replace-with-a-local-password --socks5-hostname 127.0.0.1:1080 https://example.com/
```

多节点入口在 `fleet.json` **顶层**配置一次：

```json
{
  "listen": "127.0.0.1:2080",
  "lc_socks_username": "local-user",
  "lc_socks_password": "replace-with-a-local-password",
  "strategy": "priority",
  "nodes": [
    {"name": "东京-01", "config_file": "./tokyo/client.json"},
    {"name": "备用", "config_file": "./standby/client.json"}
  ]
}
```

```sh
lc fleet -config ./fleet.json
curl -U local-user:replace-with-a-local-password --socks5-hostname 127.0.0.1:2080 https://example.com/
```

`fleet` 的子 `client.json` 即使带有这两个字段也**不会**成为各节点的独立口令：
它们被忽略，只有 `fleet.json` 顶层的一对生效。fleet 入口先认证，再按原策略
轮转、探测并取得会话；错误密码、未知用户名或只提供无认证方法都不会推进轮转
或让启用中继执行会话获取。通过认证后的 SOCKS 请求才交给选中的子客户端处理。
直接运行 `lc client` 时没有 fleet 这一层，仍由该客户端自己的字段启用认证。
订阅导出只包含节点链接，不会携带 fleet 顶层的本机认证设置；导入后的 fleet
默认无认证，需要时由部署者重新配置，在线 `subscription fetch` 也不拉取该设置。

## 握手与兼容性

- 未配置凭据时仍按原行为选择方法 `00`（无需认证），CONNECT 与 UDP ASSOCIATE
  的线格式不变。此时不应把入口暴露到公网；新增能力是显式保护，不是自动把
  所有旧监听改成安全监听。
- 配置凭据后，客户端问候必须提供方法 `02`（用户名/密码）；即使同时提供方法
  `00`，服务也只选择 `02`。没有 `02` 时返回方法不可接受并关闭。随后按 RFC 1929
  读取版本、长度、用户名/密码，校验成功才继续读取 SOCKS 请求。版本不对、
  零长度、截断或错误凭据不会进入 CONNECT、UDP ASSOCIATE 或节点选择。
- SOCKS 协商与请求继续受已有单连接 15 秒握手期限约束；实现的用户名和密码
  对等长输入使用标准库常量时间比较；帧内长度字段仍按协议明文读取，本实现不
  承诺隐藏长度、耗时或其它侧信道，也没有完整的形式化侧信道审计。认证失败直接
  关闭，没有失败计数、锁定、延迟退避、验证码、防暴力破解或账户管理机制。
- 这是本地 SOCKS5 入口凭据，与 relay 的客户端 Ed25519 身份、`lc://` 链接和
  管理面板管理员密码彼此独立；它不发送给 relay，也不改变 LC-1、TLS、QUIC、
  Webhook 或流量统计。配置的凭据只在该客户端或 fleet 进程内存及配置文件中，
  fleet 不会把顶层口令复制进每个子客户端的保留配置。
- 新字段是严格 schema 的一部分。省略它们的旧配置继续可用于新版和旧版；
  旧版二进制不认识这两个字段，会拒绝已写入新字段的配置，需要先升级入口
  二进制。未启用该功能时不要求 relay 或对端升级，本地认证也不进行任何版本
  协商。认证成功不改变已支持的 CONNECT/UDP 语义、协议能力或上游权限。

## 安全边界

RFC 1929 在本地 SOCKS5 TCP 上以明文传输口令；它不是 TLS，也不是 LC-1 的
认证帧加密。它可阻止不知道凭据的普通本地 SOCKS 客户端直接建立代理请求，但
不能防止能读取进程内存、配置文件、调试进程或复制该账户权限的本机攻击者，
也不提供多用户隔离、最小权限、匿名性、抗重放网络协议或抗流量分析保证。
不要经公网或不可信局域网使用本地明文 SOCKS 入口；监听仍应只用回环或受控的
本机/加密通道，并限制配置和进程访问。

认证只作用于本地 SOCKS5 控制握手。CONNECT 的后续字节流不会逐包再次检查该
口令。UDP ASSOCIATE 必须先经认证控制连接建立，但 SOCKS5 UDP 数据报不携带
RFC 1929 凭据，现有实现仍只按控制连接对端 IP 和首个合法数据报锁定对端端口
的规则约束本机关联。因此该选项不把 UDP 数据报变成逐包认证，也不能替代
主机访问控制或保护一个已泄露的 UDP 关联端口；它不是本机多租户隔离机制。

默认关闭、无认证兼容、强制方法选择、错误/畸形输入和真实 TCP、UDP 回环行为
的验证结果在完成 GitHub Actions 运行后记录于
[v2.23.0 发布说明](RELEASE_v2.23.0.md)。
