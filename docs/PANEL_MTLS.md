# 实验性：为 HTTPS 管理面板要求可信客户端证书（`v2.20.0`）

`v2.20.0` 在可选 HTTPS 管理入口上增加**默认关闭**的 mTLS 传输门禁。启用后，
访问 HTTPS listener 的客户端必须在 TLS 握手时提交由显式私有 CA 包签发的
有效客户端证书，然后才能到达管理页、健康接口或登录 API。默认回环明文管理
入口及 LC-1 数据面不使用这项检查。

这是实验性的可选传输认证基础，不是完整的零信任网关、证书生命周期系统或
管理员/RBAC 实现。它不改变管理员密码、会话 Cookie、CSRF、配额或客户端
bundle，也不把普通 LC-1 会话、SOCKS5 或其他传输升级为 mTLS。

## 启用方式

先按 [PANEL_HTTPS.md](PANEL_HTTPS.md) 开启 HTTPS listener，再在同一 `lcd`
进程配置一个 CA 信任包：

| 命令行 | 环境变量 | 作用 |
| --- | --- | --- |
| `-panel-tls-client-ca` | `LC_PANEL_TLS_CLIENT_CA` | PEM CA 信任包路径；非空时只允许持有可信客户端证书的 TLS 客户端 |

CA 文件只含用于验证客户端的公开证书，**不要把 CA 私钥或客户端私钥复制到
服务器**。信任包是完整的显式信任集，不会合并系统根证书或公共 CA。包内每个
证书块都必须是当前有效、`BasicConstraints` 为 CA 且 `keyUsage` 允许
`keyCertSign` 的 X.509 v3 CA 证书，可以追加多个受信根/中间 CA；非 PEM 尾随
内容、空文件、私钥块、普通叶子证书、过期或尚未生效的 CA 会被
拒绝，服务不会以“只警告”的方式继续启动。

例如在 rootless 安装的环境文件中保留回环明文端口，并设置：

```sh
LC_PANEL_TLS_LISTEN=panel.example.com:9443
LC_PANEL_TLS_CERT=/home/user/.config/lc/panel-fullchain.pem
LC_PANEL_TLS_KEY=/home/user/.config/lc/panel-key.pem
LC_PANEL_TLS_CLIENT_CA=/home/user/.config/lc/admin-client-ca.pem
```

随后执行 `lc-user restart`；root 档执行 `systemctl restart lc`。只设置 CA 而
没有 HTTPS listener、CA 不可读或格式不符都会使启动失败，不会静默回退到无
客户端认证的 TLS。HTTPS 的服务器证书仍可复用中继证书或使用独立证书；启用
mTLS 不要求换用公共可信服务器证书，但客户端仍需按自己的信任策略验证服务器。

`deploy.sh` 与 `deploy-rootless.sh` 只为**新安装**的 `lc.env` 增加空默认项
`LC_PANEL_TLS_CLIENT_CA=`；已有安装需手工编辑环境文件，升级不会覆盖它。
rootless 的 HTTPS 端口仍须为 `1024..65535`。两个安装脚本都不会自动改防火墙。

## 客户端证书示例

下面的开发机命令仅示范如何生成一个专用测试 CA 和客户端身份。实际部署应使用
自己受控的 PKI，保护 CA 私钥、限制签发权限并设定合适的有效期。不要把开发
CA 私钥部署到中继。

```sh
umask 077
openssl req -x509 -newkey rsa:2048 -nodes -sha256 -days 365 \
  -keyout admin-ca.key -out admin-ca.pem -subj '/CN=lc dashboard admin CA' \
  -addext 'basicConstraints=critical,CA:TRUE' \
  -addext 'keyUsage=critical,keyCertSign,cRLSign'
openssl req -new -newkey rsa:2048 -nodes -sha256 \
  -keyout operator-1.key -out operator-1.csr -subj '/CN=operator-1'
printf '%s\n' 'basicConstraints=critical,CA:FALSE' \
  'keyUsage=critical,digitalSignature' 'extendedKeyUsage=clientAuth' \
  > operator-1.ext
openssl x509 -req -in operator-1.csr -CA admin-ca.pem -CAkey admin-ca.key \
  -CAcreateserial -days 90 -sha256 -extfile operator-1.ext -out operator-1.pem
```

只把 `admin-ca.pem`（受控时也可以是包含必要中间证书的 CA 包）放到服务器配置
的路径。浏览器或 API 客户端使用 `operator-1.pem` 与 `operator-1.key`；是否
导入系统/浏览器证书库取决于客户端。签发者不受信、无客户端证书、用途不含
`clientAuth`、已过期或证书链不完整的握手会被拒绝，客户端通常看到 TLS
握手失败，而不是管理 API 的 JSON 错误。

## 校验与并存边界

- HTTPS listener 最低 TLS 1.3，由 Go 的 `RequireAndVerifyClientCert` 验证
  客户端证书链、有效期和客户端认证用途。通过后仍使用原管理登录、会话和写
  请求 CSRF 校验；mTLS 不会自动登录或识别 `operator-1`，也不会限制这个身份
  只能访问哪些 API。`/api/health` 同样在 TLS 门禁之后，不向未认证客户端公开。
- **明文入口仍然运行且不受 mTLS 保护。** `LC_PANEL_LISTEN` 保持原回环 HTTP
  行为，本机进程仍可访问它；本版没有单独关闭明文监听的开关。不要把明文端口
  公开到不可信网络，也不要把“HTTPS 启用了 mTLS”理解为整个 `lcd` 进程或
  LC-1 中继都要求客户端证书。中继的 `TLSConfig` 不会被写入 `ClientCAs` 或
  `ClientAuth`。
- CA 包只在启动时读取，客户端证书也在每次握手时由标准库检查；本版没有文件
  监视、热重载、ACME、自动签发或续期。替换信任包、撤销某个客户端或修改
  服务器证书后需要重启；撤销主要靠从 CA 包移除签发 CA 并重启，未实现 CRL、
  OCSP、短期证书自动轮换或按单个已签发叶子证书的实时拒绝列表。运行中 CA
  到期后，新握手自然失败。
- 如果 TLS 由反向代理终止，`lcd` 的 listener 没有收到客户端证书，本功能
  不覆盖该拓扑；需要在终止 TLS 的代理上正确配置并验证 mTLS，且不要把代理
  到 `lcd` 的明文回环链路当作已受 mTLS 保护。

## 验证口径

Go 回环测试验证默认不改中继与明文配置、配置 CA 后必须同时提供有效客户端
证书和 HTTP/2、无可信证书/错误签发者/错误扩展用途/过期证书被拒绝、多个 CA
根可作为显式信任包，以及非法 CA 内容、缺失 listener 等启动错误。

真实安装验收在两档已有 HTTPS 场景之外各运行一个独立 mTLS 场景：用
OpenSSL 在临时目录生成专用 CA 与客户端身份，以已安装 `lcd` 启动额外 HTTPS
入口，先确认持有证书的请求可用、无证书请求失败且同进程明文健康接口仍可用；
再由真实 Chromium 自动出示该 PEM 客户端证书与密钥完成首次设置、检查
`Secure` 会话 Cookie、刷新与运行条，并清理临时状态。该测试接受临时自签
服务器证书，只证明托管 Linux 与测试浏览器中的行为，不是对所有浏览器证书
选择界面、硬件令牌、真实公网 PKI 运维或第三方审计的保证。
