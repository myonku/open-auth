# OpenAuth 前端

OpenAuth 是面向内部业务系统的统一认证接入平台。前端使用 React、TypeScript 和 Material UI 9.5.0。运行 npm ci 后，用 npm run dev 预览控制台基线，或用 npm run build 生成静态产物。

- [控制台骨架](src/layouts/DashboardLayout.tsx)采用官方 CRUD Dashboard 的顶栏、桌面侧栏与移动抽屉。
- [官方 Custom Theme](src/theme/AppTheme.tsx)提供模板的配色、Inter 字体、圆角和组件样式。控制台沿用该主题的系统明暗模式。
- [产品标识](src/brand.ts)提供 OpenAuth 名称与定位，顶栏当前使用文字标识。
- [MUI 模板参考](.templates/README.md)提供 CRUD Dashboard、Shared Theme、Sign In 和 Sign Up 源码及 MIT 许可证。

控制台预览展示平台概览、应用接入与管理范围。业务路由、真实登录、表格和表单在对应工作包中实现。

- [F-01 注册与管理终端设计](.docs/F-01-注册与管理终端设计.md)
- [终端接口消费域](.docs/api/README.md)
- [公共需求](../../.docs/S-01-初版需求计划.md) · [系统架构](../../.docs/S-03-初版架构设计.md)
