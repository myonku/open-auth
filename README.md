# OpenAuth

OpenAuth 是面向内部业务系统的统一认证接入平台，为员工和内部 Web 应用提供统一账号、单点登录、应用准入与组织管理。业务系统通过 OpenID Connect 接入，并管理自身的角色和操作权限。员工可使用独立登录名，邮箱选填。

当前实现提供账号与组织审批、应用授权、可选邮箱和凭据恢复。业务应用通过独立登记和凭证执行 OIDC、准入、心跳、撤销与对账。

控制台分为个人中心、组织工作台和系统管理。个人中心提供站内消息、直属名单、申请进度及应用快登。组织工作台支持履职快选、树定位和审批与激活待办。系统管理提供跨基地组织树、全局账号、基地启用、应用登记和审计。 [F-01 页面设计](web/frontend/.docs/F-01-注册与管理终端设计.md)

## 本地开发

在仓库根目录用 PowerShell 7 执行。

```powershell
./scripts/dev/setup.ps1
./scripts/dev/start.ps1
```

setup 创建 Git 忽略的 `.env.development` 并初始化持久开发库。start 用同一文件构建并启动当前应用。编辑该文件即可修改本地端口、管理员和依赖连接。 [日常启动说明](deploy/development.md) · [配置示例](.env.example)

一次性实操和自动化回归使用各自的隔离数据库。 [隔离测试说明](deploy/testing.md)

从文档导航开始。部署边界、前端承载和可选邮箱的决策见 S-13。 [文档导航与阅读顺序](.docs/README.md) · [S-13 设计决策与现状衔接](.docs/S-13-设计决策与现状衔接.md)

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
- [P-05 控制台优化与平台能力](.docs/P-05-控制台优化与平台能力实施计划.md)
- [MySQL 基线及表清单](schemas/README.md)
- [M0 依赖与发布清单](deploy/m0-release.md)
- [文档归档与结项计划](.docs/archive/README.md)

## 模块入口

- [authenticator · 身份与准入模块](backend/internal/authenticator/README.md)
- [engine · 自研认证引擎模块](backend/internal/engine/README.md)
- [gateway · HTTP 入口](backend/internal/gateway/README.md)
- [frontend · 注册与管理终端](web/frontend/README.md)
