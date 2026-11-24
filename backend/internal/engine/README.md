# engine · 认证引擎

Go 后端的自研认证模块，基于成熟协议库提供密码、中央会话、OIDC 和令牌能力。引擎源码与领域契约在此目录，存储纳入统一 MySQL 基线。

包根目录承载引擎服务和进程内协议契约。引擎私有的 `internal/fositeadapter`、`internal/password` 和 `internal/signing` 分别承载 Fosite 事务适配、密码散列和签名密钥。

- [EA领域接口索引](.docs/api/README.md)

- [E-01 认证引擎接入设计](.docs/E-01-认证引擎接入设计.md)
- [公共需求](../../../.docs/S-01-初版需求计划.md) · [系统架构](../../../.docs/S-03-初版架构设计.md)

引擎是本系统自托管的登录协议组件。首期不接第三方身份源，平台账号和准入事实归 authenticator。见 [S-08 工程布局与部署单元](../../../.docs/S-08-工程布局与部署单元.md)。
