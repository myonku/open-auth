# M1 本地验收

M1 使用 [go.mod](../backend/go.mod) 和 [go.sum](../backend/go.sum) 锁定 Fosite v0.49.0。Fosite 授权码与刷新处理器、PKCE 校验和不透明授权码/刷新值策略在同一 MySQL 签发事务内使用。RS256 签名及验证使用 go-jose v4，互通测试使用独立的 coreos/go-oidc v3 和 Go OAuth2 客户端。沿用 MySQL 基线 2，DDL 由 M0 的基线清单导入。

## 重跑验收

从仓库根目录运行以下命令。测试使用 MySQL 运行账号创建一个随机命名的 `m1_test_*` 空库，按清单导入 schema 并在结束时清理该测试库。开发库的业务数据保持原样。运行账号需要本地建库权限。

```powershell
docker compose -f compose.dev.yaml up -d --wait
. ./scripts/dev/set-local-env.ps1
$env:OPEN_AUTH_M1_TEST_DSN = $env:OPEN_AUTH_MYSQL_DSN
Set-Location backend
go test -mod=readonly ./... -count=1 -v
```

测试启动真实 HTTP 入口和持久化存储，记录结果见 [P-01](../.docs/P-01-架构与选型验证计划.md)。

## 启用本地夹具入口

`seed-m1` 和 `serve -m1` 只接受开发或测试环境及回环监听。从仓库根目录初始化 M1 专用库，再在同一 PowerShell 会话准备秘密。以下命令适用于默认开发 DSN，自定义 DSN 时把数据库名设为所用的 M1 专用库。

```powershell
pwsh -NoProfile -File scripts/db/init-local.ps1 -Database open_auth_m1
. ./scripts/dev/set-local-env.ps1
$env:OPEN_AUTH_MYSQL_DSN = $env:OPEN_AUTH_MYSQL_DSN -replace '/open_auth$', '/open_auth_m1'
Set-Location backend
```

| 环境变量 | 用途 |
| --- | --- |
| `OPEN_AUTH_M1_PASSWORD` | `m1-user` 的测试密码，15–128 字符 |
| `OPEN_AUTH_M1_PLATFORM_SECRET` | 配置中的平台客户端秘密 |
| `OPEN_AUTH_M1_A_SECRET`、`OPEN_AUTH_M1_B_SECRET` | `m1-a-client`、`m1-b-client` 的客户端秘密，访问受众分别为 `m1-a-api`、`m1-b-api` |
| `OPEN_AUTH_M1_A_CREDENTIAL`、`OPEN_AUTH_M1_B_CREDENTIAL` | A、B 各自的应用准入凭证 |

客户端秘密和应用凭证各自独立，至少 32 字节。签名和指纹环在种子与运行进程间使用同一份部署秘密。运行 `set-local-env.ps1` 可为当前测试会话生成临时秘密。

```powershell
go run ./cmd/open-auth seed-m1 -config ../config.toml -callback-origin http://127.0.0.1:19090
go run ./cmd/open-auth serve -config ../config.toml -m1
```

A 和 B 回调分别为所给 origin 的 `/callback/a` 和 `/callback/b`。应用准入凭证有效期为 24 小时。平台回调来自 TOML。OIDC 端点由固定 issuer 的 `/.well-known/openid-configuration` 宣告，入口定义见 [OpenAPI](../backend/internal/gateway/.docs/api/openapi.yaml)。夹具中，账号在登记所属基地拥有有效成员关系时可准入，平台客户端检查有效账号。M2 将此资格判定替换为实际来源图，并接入 BFF 和管理员流程。

签发、绑定和准入成功各自与审计同事务提交。签发后绑定失败时返回拒绝或依赖错误，已消费材料必须重新授权。签发私钥仅在引擎模块内使用，JWKS 从公钥表读取。M1 验收按数据库 `published`、`active`、`retiring` 和 `revoked` 状态演练重叠轮换，生产轮换编排和恢复见 S-08 和后续阶段。
