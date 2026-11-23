# Material UI 模板参考

从本地 project-builder 的 frontend/.templates 复制 Material UI v9.5.0 官方模板。随附上游 [MIT 许可证](LICENSE)。

| 模板 | OpenAuth 用途 |
| --- | --- |
| [CRUD Dashboard](crud-dashboard/README.md) | 顶栏、桌面侧栏、移动抽屉及后台页面布局 |
| [Shared Theme](shared-theme/) | 提供 OpenAuth 当前使用的官方 Custom Theme 源码 |
| [Sign In](sign-in/README.md) | 参考引擎登录及找回页面的布局和状态提示 |
| [Sign Up](sign-up/README.md) | 参考邮箱自助注册和申请表单 |

运行代码使用复制到 [src/theme](../src/theme/) 的 AppTheme、themePrimitives 和组件覆盖。上游的 TypeScript 和 JavaScript 源文件保存在此处。官方预览器用 custom 表示 Custom Theme，用 material2 表示 Material Design 2。选中 material2 时传入 disableCustomTheme，AppTheme 跳过模板主题。升级时核对上游 tag，并验证主题与运行组件的兼容性。 [官方主题选择器](https://github.com/mui/material-ui/blob/v9.5.0/docs/src/modules/components/TemplateFrame.js)页面、权限与凭据流程见 [F-01](../.docs/F-01-注册与管理终端设计.md)。 [上游源码 v9.5.0](https://github.com/mui/material-ui/tree/v9.5.0/docs/data/material/getting-started/templates)
