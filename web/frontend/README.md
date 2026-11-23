# OpenAuth 前端

OpenAuth 是面向内部业务系统的统一认证接入平台。前端使用 React、TypeScript 和 Material UI 9.5.0。运行 `npm ci` 后用 `npm run build` 构建静态产物。在同源 Go 服务上查看真实登录和业务数据，本地启动见 [本地开发与实操](../../deploy/development.md)。

- [控制台骨架](src/layouts/DashboardLayout.tsx)采用官方 CRUD Dashboard 的顶栏、桌面侧栏与移动抽屉。
- [官方 Custom Theme](src/theme/AppTheme.tsx)提供模板的配色、Inter 字体、圆角和组件样式。控制台沿用该主题的系统明暗模式。
- [产品标识](src/brand.ts)提供 OpenAuth 名称与定位，顶栏当前使用文字标识。
- [MUI 模板参考](.templates/README.md)提供 CRUD Dashboard、Shared Theme、Sign In 和 Sign Up 源码及 MIT 许可证。

首版提供个人中心、组织与成员、审批工作台、应用与授权、注册和凭据操作。登录和注册页面沿用官方 Sign In 与 Sign Up 的卡片布局。管理页面采用模板的顶栏、侧栏、表单和列表结构。凭据表单由同源入口接收，页面请求使用 Cookie 和 CSRF，页面离开时不保留展示的秘密。

- [F-01 注册与管理终端设计](.docs/F-01-注册与管理终端设计.md)
- [终端接口消费域](.docs/api/README.md)
- [公共需求](../../.docs/S-01-初版需求计划.md) · [系统架构](../../.docs/S-03-初版架构设计.md)
