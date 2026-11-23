# 隔离测试与一次性实操

日常开发使用持久化的 `.env.development` 和开发库。以下验证流程使用独立数据库，适合复测当前主线。 [日常本地开发](development.md)

## 自动化集成

在仓库根目录运行。若还没有本地环境文件，先用 `./scripts/dev/setup.ps1 -PrepareOnly` 生成。

```powershell
./scripts/dev/test-integration.ps1
./scripts/dev/test-integration.ps1 -Race
```

脚本读取 `.env.development` 并启动 MySQL。可在文件中指定 `OPEN_AUTH_INTEGRATION_MYSQL_DSN`，留空时使用本地开发连接。连接账号需有创建和删除测试数据库的权限。Go 套件为每个场景建立随机命名的 `open_auth_it_*` 数据库，导入当前空库基线，测试结束后清理。开发库不作为回归数据源，测试无需运行独立前端进程。

测试启用与正式进程相同的路由和业务用例，由正常的管理员初始化、BFF 登录、创建账号、激活、组织审批和应用登记建立用例数据。可用 `go -C backend test ./...` 运行轻量测试。独立 MySQL 集成由环境文件驱动的脚本启用。

## 一次性浏览器实操

1. 在根目录运行 `./scripts/dev/setup.ps1 -EnvFile .env.acceptance.local -PrepareOnly`。该文件与开发配置分别生成自己的管理员材料和密钥。
2. 编辑 `.env.acceptance.local`，将 `OPEN_AUTH_DEV_DATABASE` 改为独立的空库名，例如 `open_auth_acceptance`。若开发服务正在运行，将 HTTP 监听、issuer、回调和邮件链接统一切到另一个端口。
3. 运行 `./scripts/dev/setup.ps1 -EnvFile .env.acceptance.local` 和 `./scripts/dev/start.ps1 -EnvFile .env.acceptance.local`，用隔离文件里的管理员登录并实操。
4. 实操完成后停止该进程。需要回收数据时，先核对库名和验收结果，再按本次验收的数据保留要求清理。测试邮箱及 Compose 依赖可与开发环境共用。

根目录的 `.env.*.local` 文件由 Git 忽略。历史验收记录见 [开发实施计划](../.docs/P-01-架构与选型验证计划.md)。
