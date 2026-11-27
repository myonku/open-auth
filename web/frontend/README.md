# OpenAuth 前端

OpenAuth 前端使用 React、TypeScript 和 Material UI 9.5.0。在本目录运行 `npm ci` 和 `npm run build`，生成 `dist/`。Go 网关同源提供页面、静态资源、OIDC 与业务 API，登录和凭据流程通过网关验证。 [本地开发与实操](../../deploy/development.md)

| 目录 | 职责 |
| --- | --- |
| [src](src) | `main.tsx` 加载自托管思源宋体（Noto Serif SC），`App.tsx` 安装 Custom 主题、Emotion CSP nonce 与模板通知和对话框 Provider |
| [src/router](src/router) | BrowserRouter 路由、网关注入的登录与退出交互、控制台会话及职责检查 |
| [src/layouts](src/layouts) | CRUD Dashboard 顶栏、可折叠侧栏和手机抽屉，Sign In / Sign Up 认证卡片 |
| [src/theme](src/theme) | 官方 Shared Theme Custom 预设与 CRUD Dashboard 组件覆盖 |
| [src/i18n](src/i18n) | 语言注册、浏览器偏好、命名空间和类型化语义键，初始支持简体中文 |
| [src/api](src/api) | 同源请求、CSRF、幂等请求头与接口类型 |
| [src/components](src/components) · [src/hooks](src/hooks) | 模板页面容器、Data Grid、外置标签表单、数据加载、通知与确认 |
| [src/views](src/views) | 公开概览与接入文档、注册与凭据、个人中心、组织工作台和系统管理 |

官方模板源码和 MIT 许可证位于 [`.templates`](.templates/README.md)。原型沿用 Custom 预设及 CRUD Dashboard、Sign In 和 Sign Up 的组件与样式，页面以 MUI 组件组合现有 OpenAuth 流程。

控制台浏览器回归使用隔离数据库、真实 Go 入口和生产构建，由 Playwright 驱动 Chromium。 [可重复验收步骤](../../deploy/testing.md#控制台自动化浏览器验收)

- [F-01 页面、模板复用与部署配置](.docs/F-01-注册与管理终端设计.md)
- [F-01 §8 国际化规范、文案分区和语义键](.docs/F-01-注册与管理终端设计.md#8-前端国际化)
- [FA-01 路由与接口映射](.docs/api/FA-01-终端接口消费域.md)
- [系统架构](../../.docs/S-03-初版架构设计.md) · [配置、部署与运维](../../.docs/S-08-工程布局与部署单元.md)
