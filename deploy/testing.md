# 隔离测试与一次性实操

日常开发使用持久化的 `.env.development` 和开发库。以下验证流程使用独立数据库，适合复测当前主线。 [日常本地开发](development.md)

## 自动化集成

在仓库根目录运行。若还没有本地环境文件，先用 `./scripts/dev/setup.ps1 -PrepareOnly` 生成。

```powershell
./scripts/dev/test-integration.ps1
./scripts/dev/test-integration.ps1 -Race
```

脚本读取 `.env.development` 并启动 MySQL 与 MongoDB。可指定 `OPEN_AUTH_INTEGRATION_MYSQL_DSN`，留空时使用本地开发连接。测试连接账号需有创建和删除隔离库的权限。Go 套件为每个场景建立随机命名的 `open_auth_it_*` 数据库，测试结束后清理。共享 Inbox 验收另用一个隔离业务数据库，头像测试复用本地 Compose 的集合校验规则。开发库不作为回归数据源，测试无需运行独立前端进程。

测试启用与正式进程相同的路由和业务用例，由正常的管理员初始化、BFF 登录、创建账号、激活、组织审批和应用登记建立用例数据。可用 `go -C backend test ./...` 运行轻量测试。独立 MySQL 集成由环境文件驱动的脚本启用。

M3 验收用例位于 [应用交付与生命周期](../backend/internal/gateway/acceptance/delivery_test.go)和[资料、Logo 及审计](../backend/internal/gateway/acceptance/profile_test.go)。故障通过隔离数据库触发器、可控时间数据及回环 MongoDB 断连端口复测。业务受保护 API 由两个独立监听实例验证。

[P-03 验收用例](../backend/internal/gateway/acceptance/cross_base_test.go)覆盖基线 5 到 6 升级、两个基地上的准入与冻结、当面重置、平台会话拒绝，以及直属成员名单的字段、分页和退出。

## 控制台自动化浏览器验收

从仓库根目录运行。测试用新的 MySQL 隔离库和真实 Go 网关提供生产 `dist`，由浏览器走同源 OIDC、Cookie 和 CSRF。第一种方式使用 Playwright 自带的 Chromium。

```powershell
npm --prefix web/frontend ci
npm --prefix web/frontend run build
npm --prefix web/frontend exec -- playwright install chromium
./scripts/dev/test-integration.ps1 -ConsoleBrowser
```

也可传 `-ChromiumExecutable` 使用已安装的 Chrome。需要查看布局时传 `-EvidenceDirectory` 指向绝对目录，输出分别覆盖桌面、390px 窄屏和 320px 深色场景。测试凭据经夹具进程标准输入传给浏览器，失败截图遮盖密码和一次性结果控件。

夹具建立两个基地、兼任管理员、多关系成员、超过一页的直属名单和超过 250 个节点的目录分支。P-05 在同一工装覆盖同名组织、320/390/768/1440 像素导航、页内操作、归档树定位、消息、邀请及独立试点业务入口。 [Go 夹具与接口断言](../backend/internal/gateway/acceptance/console_test.go) · [浏览器步骤](../web/frontend/scripts/p04-console.mjs) · [P-05 验收矩阵](../.docs/P-05-控制台优化与平台能力实施计划.md#5-验收门槛)

P-05 的隔离接口验收使用 `TestP05ConsoleQueries`、`TestP05Messages`、`TestP05QuickLogin` 和 `TestP05UpgradeBaseline6`。账号队列在真实 MySQL 中核对邮件排队、发送和设密事实。消息使用审批回滚及物化中断验证重试。快登使用独立 OIDC 客户端、真实回调和受保护 API 核对准入主体。回退演练按数据库基线说明从备份恢复原版成套构建。 [配套发布和回退](../schemas/README.md#p-05-配套发布与回退)

## 一次性浏览器实操

1. 在根目录运行 `./scripts/dev/setup.ps1 -EnvFile .env.acceptance.local -PrepareOnly`。该文件与开发配置分别生成自己的管理员材料和密钥。
2. 编辑 `.env.acceptance.local`，将 `OPEN_AUTH_DEV_DATABASE` 改为独立的空库名，例如 `open_auth_acceptance`。`OPEN_AUTH_MONGO_DATABASE` 留空时自动使用同名 MongoDB 库，也可显式设置另一独立库名。若开发服务正在运行，将 HTTP 监听、issuer、回调和邮件链接统一切到另一个端口。
3. 运行 `./scripts/dev/setup.ps1 -EnvFile .env.acceptance.local`。核对输出的 MySQL 和 MongoDB 库名均属于验收环境，再运行 `./scripts/dev/start.ps1 -EnvFile .env.acceptance.local`。用该文件里的管理员登录并实操。配对无法核实时，服务暂停头像清理并拒绝上传。
4. 实操完成后停止该进程。需要回收数据时，核对两端库名和验收结果，再按本次验收的数据保留要求清理。测试邮箱及 Compose 依赖可与开发环境共用。

M3 界面复测使用桌面和 390 像素窄屏。以键盘提交登录后，在个人中心分别修改显示名和电话并上传、移除 PNG 头像。在桌面登记应用，在页内结果区核对两类一次性凭证并验证离页清除。使用测试应用凭证发送心跳并上传 Logo，在登记详情查看连接和水位，再执行暂停及恢复。用新浏览器执行该应用的 OIDC 授权，核对登录页 Logo。最后在审计页按操作类型筛选并导出 CSV。通过另一会话先保存资料再在旧页面提交，可复现版本冲突；隔离环境中断头像存储可复现默认头像和上传失败。

P-03 界面复测时，在桌面账号目录选择跨基地类型代建，检查创建结果、类型列和展示名修改。以普通成员在 390 像素窄屏打开自己的直属名单，核对名单页、分页及返回组织树后的焦点。准备多个直属组织和超过 50 人的名单时，逐组织复核分页。

根目录的 `.env.*.local` 文件由 Git 忽略。历史验收记录见 [开发实施计划](../.docs/P-01-架构与选型验证计划.md)。
