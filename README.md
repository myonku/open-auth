# OpenAuth

OpenAuth 是面向内部业务系统的统一认证接入平台，为员工和内部 Web 应用提供统一账号、单点登录、应用准入与组织管理。业务系统通过 OpenID Connect 接入，并管理自身的角色和操作权限。员工可使用独立登录名，邮箱选填。

M2 提供真实账号与组织审批、应用授权来源、可选邮箱、凭据恢复和首版管理终端。平台通过同源会话使用 OIDC，业务应用继续使用独立登记、凭证和准入。

## 本地开发

用 Docker Compose 启动 MySQL、MongoDB 和 Mailpit，构建前端并启动 Go 单体。新开 M2 开发库、管理员初始化与升级步骤见 [M2 本地运行与验收](deploy/m2-local.md)。

默认入口为 [OpenAuth 管理终端](http://localhost:8080/)，运维可查看 [存活探针](http://localhost:8080/health/live) 和 [就绪探针](http://localhost:8080/health/ready)。业务应用文档由同一进程提供。 [接入文档目录](http://localhost:8080/v1/public/integration)

Compose 默认端口为 MySQL 13306、MongoDB 27018、SMTP 11025 和 Mailpit Web 18025，全部绑定本地回环。 [端口覆盖](.env.example) · [前端开发说明](web/frontend/README.md) · [部署设计](.docs/S-08-工程布局与部署单元.md)

M1 的运行参数、夹具和可重复验收命令见 [M1 本地验收](deploy/m1-local.md)。

从[文档导航与阅读顺序](.docs/README.md)开始。单体和邮箱变更的决策及工程差距见[S-13](.docs/S-13-设计决策与现状衔接.md)。

## 全局文档

- [S-01 需求说明](.docs/S-01-初版需求计划.md)
- [S-02 全局设计与实施约定](.docs/S-02-全局设计与实施约定.md)
- [S-03 系统总体架构](.docs/S-03-初版架构设计.md)
- [S-08 配置、部署与运维](.docs/S-08-工程布局与部署单元.md)
- [S-09 系统功能设计](.docs/S-09-系统功能设计.md)
- [S-10 接口与事件公共规范](.docs/S-10-接口与事件公共规范.md)
- [S-11 领域数据与一致性](.docs/S-11-领域数据与一致性设计.md)
- [S-12 认证安全与威胁边界](.docs/S-12-认证安全与威胁边界.md)
- [S-14 需求追踪与验收矩阵](.docs/S-14-需求追踪与验收矩阵.md)
- [P-01 开发实施与验证计划](.docs/P-01-架构与选型验证计划.md)
- [P-02 轻量认证引擎选型结论](.docs/P-02-轻量认证引擎自研可行性评估.md)
- [MySQL 基线及表清单](schemas/README.md)
- [M0 依赖与发布清单](deploy/m0-release.md)
- [文档归档约定](.docs/archive/README.md)

## 模块入口

- [authenticator · 身份与准入模块](backend/internal/authenticator/README.md)
- [engine · 自研认证引擎模块](backend/internal/engine/README.md)
- [gateway · HTTP 入口](backend/internal/gateway/README.md)
- [frontend · 注册与管理终端](web/frontend/README.md)
