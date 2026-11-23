# M2 本地运行与验收

M2 使用基线 3 的 MySQL 和真实组织、账号、审批、授权来源。后端在同一监听地址提供前端、平台会话和 OIDC。默认访问 [OpenAuth 管理终端](http://localhost:8080/)。

## 启动

在仓库根目录运行以下命令。示例创建独立开发库 `open_auth_m2`，可继续保留原有开发和 M1 数据。空库初始化只执行一次。

```powershell
docker compose -f compose.dev.yaml up -d --wait
./scripts/db/init-local.ps1 -Database open_auth_m2
npm --prefix web/frontend ci
npm --prefix web/frontend run build
```

在同一个 PowerShell 会话中设置部署秘密并启动。应保留已有库使用的签名环、指纹环、信封密钥及平台客户端秘密。开发脚本仅给当前会话缺失的变量填充临时值，适用于新建本地库。使用原库重启时继续提供相同配置和密钥。

```powershell
. ./scripts/dev/set-local-env.ps1
$env:OPEN_AUTH_MYSQL_DSN = $env:OPEN_AUTH_MYSQL_DSN -replace '/open_auth$', '/open_auth_m2'
$env:OPEN_AUTH_ADMIN_CONFIG_VERSION = '1'
$env:OPEN_AUTH_ADMIN_LOGIN = 'platform-admin'
$env:OPEN_AUTH_ADMIN_PASSWORD = Read-Host '设置至少 15 个字符的系统管理员密码' -MaskInput
$env:OPEN_AUTH_PLATFORM_SECRET = [Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
go -C backend run ./cmd/open-auth serve -config ../config.toml -frontend ../web/frontend/dist
```

管理员首次创建后，同版本同内容可以重复启动。恢复时从受控部署环境明确设置更高的 `OPEN_AUTH_ADMIN_CONFIG_VERSION`，提供新的登录名或密码，保留平台客户端秘密。可用 `initialize -config ../config.toml` 单独应用，随后用同版本配置启动。更低版本或同版本不同内容会被拒绝。此命令不打印密码或秘密。

已有基线 2 的**真实业务库**需在备份和停止后端后，由迁移账号应用 [014](../schemas/mysql/014_platform_workflows.sql)，再核对 `schema_baseline.baseline_version=3`。M1 夹具库建议继续用独立测试库保存，正式平台在空基线库初始化。开发配置允许本地 HTTP，部署通过同源 HTTPS 提供页面与 API。

## 从空库建立组织

1. 系统管理员进入「组织与成员」，选择「暂不分配组织」代建基地首任候选人，可以留空邮箱。预留了邮箱的账号由系统排队发送激活邮件。空邮箱账号由管理员核验后发起当面激活，并交付登录名和一次性行动码。
2. 系统管理员用候选人账号 ID 创建基地邀请。候选人在引擎页面设密并登录后，在「审批工作台」接受。系统管理员再批准，使基地和首任职责同时生效。
3. 基地管理员创建下级组织，候选人使用本基地的有效账号。注册申请选目标部门，部门管理员审批。个人中心可提交加入、调动、退出或卸任。
4. 系统管理员按基地登记应用。基地管理员可在「应用与授权」查看根分发来源，分发给下级组织或授予使用权。用于验证 A 和 B 区分的账号应是工作组直属成员，且无基地直属成员或基地、部门管理职责。
5. 邮件可在 [Mailpit](http://localhost:18025/) 查看。SMTP 中断时，已受理的邮件任务留待重试。当面激活和重置仍可用。

## 复测

```powershell
. ./scripts/dev/set-local-env.ps1
$env:OPEN_AUTH_M1_TEST_DSN = $env:OPEN_AUTH_MYSQL_DSN
go -C backend test -mod=readonly ./... -count=1 -v
go -C backend test -mod=readonly -race ./... -count=1
```

共用的集成测试 DSN 需要本地数据库的建库权限。套件为每次运行创建和清理临时数据库，在真实 HTTP 入口覆盖 M1 协议和 M2 平台流程。浏览器验收通过后端同源入口运行，Vite 开发模式可用于单独预览公共首页。M2 将资格变化与待投递记录同事务落库，收件箱、ACK、对账和多实例下线证据由 M3 覆盖。
