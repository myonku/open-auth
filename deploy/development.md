# 本地开发与实操

在仓库根目录使用 PowerShell 7。准备 Docker Compose、Go、Node 和 npm 后，用下列命令初始化日常开发环境，再在前台启动。

```powershell
./scripts/dev/setup.ps1
./scripts/dev/start.ps1
```

`setup.ps1` 首次创建仓库根目录的 `.env.development`，生成系统管理员密码、平台客户端秘密、签名环、指纹环和信封密钥。脚本启动现有 Compose 依赖，并在 `OPEN_AUTH_DEV_DATABASE` 指定的库导入当前基线。默认使用 `open_auth_development`。重新运行 setup 会核对已有基线并复用数据。

`start.ps1` 读取同一个文件，安装缺失的前端依赖，构建前端并运行当前 Go 后端。终端可用 Ctrl+C 停止，数据和密钥供下次启动继续使用。 [就绪探针示例](http://localhost:8080/health/ready)

## 本地登录与排查

浏览器地址以 `OPEN_AUTH_OIDC_ISSUER` 配置的 origin 为准。默认打开 [OpenAuth 登录页](http://localhost:8080/login)。若本地配置为 `http://localhost:8088`，则打开 [8088 登录页](http://localhost:8088/login)。使用普通账号或系统管理员账号进入控制台。系统管理员的登录名和密码分别来自 `OPEN_AUTH_ADMIN_LOGIN` 和 `OPEN_AUTH_ADMIN_PASSWORD`。

直接访问 `/login` 会发起新的登录事务并要求输入凭据。首页的「登录」按钮使用 `/platform/login`，可复用符合平台登录条件的 SSO 会话。浏览器里只有跨基地账号的 SSO 会话时，首页入口会显示登录表单。跨基地账号应从已授权的业务应用发起登录。

如果停留在显示 `INVALID_OR_EXPIRED` 的回调地址，重新打开 `/login`。回调使用一次性事务，刷新旧地址会再次提交同一事务。该错误也可能由签发检查拒绝触发。排查时可用响应中的 `request_id` 对照审计记录，区分授权码交换和签发结果。 [网关登录路由](../backend/internal/gateway/.docs/api/GA-01-入口路由.md#控制台页面和登录返回)

## 修改设置

- 初次启动前想修改端口或登录名时，先运行 `./scripts/dev/setup.ps1 -PrepareOnly`，编辑 `.env.development`，再运行 setup 和 start。变量及默认值见 [.env.example](../.env.example)。
- 文件使用 `OPEN_AUTH_名称='值'`，支持空行及整行 `#` 注释。用 `\'` 表示值里的单引号。单引号内的美元符按字面读取。启动脚本将这份配置同时用作 Compose 和后端的开发环境基准。
- 修改 HTTP 端口时一起调整监听、issuer、平台回调和邮件链接地址。MySQL、MongoDB 及 Mailpit 的端口按文件中的 Compose 配置运行。DSN、Mongo URI 和 SMTP 地址留空时由这些本地值推导。
- 默认开发 MySQL `open_auth_development` 配对 MongoDB `open_auth`。其他本地 MySQL 库默认配对同名 MongoDB 库，可以通过 `OPEN_AUTH_MONGO_DATABASE` 指定独立库。已有库先按[数据库基线](../schemas/README.md)升级，再运行 setup 配对。
- 已有 MySQL、MongoDB 卷的密码应填入实际初始化卷时使用的值。继续使用同一个身份库时，保留相应的平台客户端秘密、签名环、指纹环和信封密钥。
- `.env.development` 由 Git 忽略，仅供本机保管。系统管理员更新登录名、别名或密码时使用更高的 `OPEN_AUTH_ADMIN_CONFIG_VERSION`，再重启进程。`OPEN_AUTH_ADMIN_ALIAS` 留空表示清除别名。相同版本同内容复用既有账号。
- 保留业务数据的库迁移按 [MySQL 基线说明](../schemas/README.md) 执行。开发 setup 对已有表的库检查版本。

Docker Compose 使用显式环境文件。需要手工查看依赖状态时，可运行 `docker compose --env-file .env.development -f compose.dev.yaml ps`。默认 [Mailpit 邮箱](http://localhost:18025/) 用于查看本地验证邮件。 [Docker Compose 环境文件](https://docs.docker.com/compose/how-tos/environment-variables/variable-interpolation/)

## 从空库开始实操

1. 以系统管理员登录，在「组织与成员」用「暂不分配组织」创建基地首任候选人。空邮箱账号走当面激活，有邮箱的账号会收到激活邮件。
2. 系统管理员用候选人账号 ID 创建基地邀请。候选人设密并登录后，在「审批工作台」接受，再由系统管理员批准并启用基地。
3. 基地管理员创建下级组织并登记任职。部门管理员可审批邮箱自助注册，普通成员可在个人中心提交加入、调动、退出或卸任申请。
4. 系统管理员登记应用，基地管理员在「应用与授权」核对分发来源。验证两个应用的准入差异时，可用一个仅具工作组直属关系的账号，授予其中一个应用使用权。
5. 在「组织与成员 → 账号目录 → 代建账号」选择「跨基地账号」。经当面激活后，用同一登录名从各基地的业务应用发起认证。展示名修改、重置和状态变更从账号目录操作。
6. 以普通成员登录个人中心，从一条直属成员关系打开「查看成员」，核对展示名、可选邮箱和状态。

自动化回归和一次性隔离实操见 [隔离测试](testing.md)。

P-06 将既有基线 8 依次迁移到 9 和 10。对于已有基线 10 的开发库，启动 v2 前先通过旧网关分类或注销非终态 `legacy` 登记。可以用与 `start.ps1` 相同的环境读取配置并执行只读预检。

```powershell
Import-Module ./scripts/dev/environment.psm1
Invoke-WithDevelopmentEnvironment (Get-DevelopmentEnvPath '') {
    go -C backend run ./cmd/open-auth check-application-cutover -config ../config.toml
}
```

`blocks_cutover` 标明需要处置的登记。新空库按当前基线初始化，考勤与生产试点分别使用独立业务库。已有目录业务库可重新执行目录消费者 DDL 补装快照暂存表。 [数据库基线及切换](../schemas/README.md#p-06-配套发布与回退) · [试点启动](../backend/appdirectory/README.md)
