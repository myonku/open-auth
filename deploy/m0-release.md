# M0 构建与部署清单

| 依赖或产物 | 锁定版本与来源 |
| --- | --- |
| Go 单进程 | Go 1.27.4，见 [go.mod](../backend/go.mod) 和 [go.sum](../backend/go.sum)。入口 `backend/cmd/open-auth` |
| 前端构建 | Node.js 24.11.0、npm 11.6.1，依赖由 [package-lock.json](../web/frontend/package-lock.json) 锁定。产物 `web/frontend/dist` |
| MySQL、MongoDB、Mailpit | 本地验收使用 MySQL 8.4.0、MongoDB 9.0.4、Mailpit 1.27.8，版本及镜像摘要见 [Compose](../compose.dev.yaml) |
| Nginx 部署候选 | `nginx:1.30.7-alpine3.24@sha256:caf4e1e032a20f9c3c5e28fc7f25ffd768ad8677b4975c54193075997b3a97e3`，镜像摘要取自 [Docker 官方镜像索引](https://hub.docker.com/layers/library/nginx/1.30.7-alpine3.24/images/sha256-4d1d4ce08432dc7dfe4af762cb224ce6b5273ae878f41e020ea2425d02ea91a4?tab=layers)。M0 本地直连后端，统一入口随部署阶段验证 |
| 数据与配置 | MySQL `schema_baseline=2`，MongoDB `001_avatar.js`，TOML `version=1`。见 [数据库基线](../schemas/README.md) |
| M1 协议库 | 选定 [Fosite v0.49.0](https://github.com/ory/fosite/releases/tag/v0.49.0)，模块摘要 `h1:KNqO7RVt/1X8F08/UI0Y+GRvcpscCWgjqvpLBQPRovo=`。接入版本与验收见 [M1 本地验收](m1-local.md) |

在 `backend` 用 `go build -mod=readonly ./cmd/open-auth` 构建。前端在 `web/frontend` 用 `npm ci` 和 `npm run build` 构建。运维通过固定后端监听地址检查两个探针。按正式发布阶段的验收要求复核候选镜像，确定数据库及 SMTP 部署版本、证书、签名 kid、迁移和恢复流程。

## 运行期秘密载荷

`env:NAME` 接收下表所列载荷。`file:绝对路径` 接收 [S-02 §3](../.docs/S-02-全局设计与实施约定.md) 的 v1 AES-256-GCM 信封，解密结果使用相同载荷格式。信封用途必须与表中一致。独立秘密源注入与 `kek_id` 匹配的 `OPEN_AUTH_KEK_ID` 和标准带填充 Base64 的 32 字节 `OPEN_AUTH_KEK`。

| TOML 引用 | 信封用途 | 载荷 |
| --- | --- | --- |
| `database.dsn_ref` | `mysql-dsn` | Go MySQL DSN，含运行账号和目标数据库。生产 TCP 使用经验证的 TLS，例如 `tls=true`。后端固定 UTC，连接预算 3 秒，池上限默认 20，禁止多语句 |
| `mongo.uri_ref` | `mongo-uri` | MongoDB URI，生产启用认证及经验证的 TLS。`mongo.database` 指定头像库 |
| `oidc.signing_keyring_ref` | `signing-keyring` | JSON `v` 为 1，`active_kid` 引用 `keys` 对象中的条目。条目包含 UTC RFC 3339 `expires_at` 及 `pkcs8`，后者为标准带填充 Base64 的 RSA PKCS#8 DER，至少 3072 位 |
| `secrets.fingerprint_keyring_ref` | `fingerprint-keyring` | JSON `v` 为 1，`active_version` 为正的 uint16。`keys` 对象键为不带前导零的十进制版本，值为标准带填充 Base64 的 32 字节指纹根密钥 |
| `secrets.envelope_key_ref` | `mail-envelope-key` | 标准带填充 Base64 的 32 字节邮件信封密钥 |
| `smtp.auth_ref` | `smtp-auth` | 可选 JSON `username` 和 `password`。未设时使用中继的连接授权，生产要求 STARTTLS |

配置和运行期秘密格式错误会使 `serve` 退出。有效配置下主库断连或 schema 版本不符返回就绪 503。开发环境允许使用 schema 已初始化的空业务库。生产就绪还核对 active 公钥与管理员记录，相关业务初始化流程见 P-01。开发用临时密钥由 [本地脚本](../scripts/dev/set-local-env.ps1) 在 PowerShell 会话内生成。
