# OpenAuth

OpenAuth 是面向内部业务系统的统一认证接入平台，为员工和内部 Web 应用提供统一账号、单点登录、应用准入与组织管理。业务系统通过 OpenID Connect 接入，并管理自身的角色和操作权限。员工可使用独立登录名，邮箱选填。

当前工程基线包含 Go 单体目录、配置预检、MySQL 空库初始化、MongoDB 头像存储配置、公开接入文档和前端预览。前端基于 Material UI 官方 CRUD Dashboard 骨架和模板原配的 Custom Theme。业务接口、认证流程和正式部署随 M1–M5 实现。

## 本地开发

在仓库根目录启动 MySQL、MongoDB、Mailpit 并导入 MySQL 空库基线。MongoDB 首次创建卷时自动初始化头像集合。

```powershell
docker compose -f compose.dev.yaml up -d --wait
pwsh -NoProfile -File scripts/db/init-local.ps1
```

默认本地端口为 MySQL 13306、MongoDB 27018、SMTP 11025 和 Mailpit Web 18025。端口覆盖见 [.env.example](.env.example)。Compose 使用开发凭据并绑定回环，初始化脚本对已有表的库会退出。

在 backend 下验证 Go 入口和配置。

```powershell
go build ./cmd/open-auth
go run ./cmd/open-auth check-config -config ../config.toml
go run ./cmd/open-auth serve -config ../config.toml
```

serve 启动当前的公开文档接口。默认可读取 [接入文档目录](http://localhost:8080/v1/public/integration)、[协议设计](http://localhost:8080/v1/public/integration/protocol.md)和[接入指南](http://localhost:8080/v1/public/integration/guide.md)。头像和应用 Logo 的业务 HTTP 接口随资料和应用接入工作包交付。

在 web/frontend 下运行 npm ci，再用 npm run dev 查看控制台基线，用 npm run build 生成 dist。 [前端开发说明](web/frontend/README.md) · [部署设计](.docs/S-08-工程布局与部署单元.md)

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
- [文档归档约定](.docs/archive/README.md)

## 模块入口

- [authenticator · 身份与准入模块](backend/internal/authenticator/README.md)
- [engine · 自研认证引擎模块](backend/internal/engine/README.md)
- [gateway · HTTP 入口](backend/internal/gateway/README.md)
- [frontend · 注册与管理终端](web/frontend/README.md)
