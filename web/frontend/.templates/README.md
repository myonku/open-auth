# Material UI 模板参考

从本地 project-builder 的 frontend/.templates 复制 Material UI v9.5.0 官方模板。随附上游 [MIT 许可证](LICENSE)。

| 模板 | OpenAuth 用途 |
| --- | --- |
| [CRUD Dashboard](crud-dashboard/README.md) | 顶栏、三种视口导航、侧栏和内容的独立滚动、模板过渡、列表与表单骨架 |
| [Shared Theme](shared-theme/) | 提供 OpenAuth 当前使用的官方 Custom Theme 源码 |
| [Sign In](sign-in/README.md) | 登录与凭据页使用卡片、背景、外置字段标签和错误样式 |
| [Sign Up](sign-up/README.md) | 注册使用同一认证卡片骨架，接入邮箱验证和申请表单 |

此处保存上游 TypeScript 和 JavaScript 源码。开发时优先复用 TypeScript 中适用的布局、组件和交互，运行代码维护在 `src`，共享主题位于 `src/theme`。升级时核对上游 tag、组件 API 和主题兼容性。 [F-01 模板复用与交互](../.docs/F-01-注册与管理终端设计.md#5-mui-复用与交互) · [上游源码 v9.5.0](https://github.com/mui/material-ui/tree/v9.5.0/docs/data/material/getting-started/templates)
