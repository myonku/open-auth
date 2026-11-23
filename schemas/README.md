# OpenAuth 数据库基线

MySQL 基线版本 3，2026-11-23。DDL 使用 MySQL 8.4 / InnoDB，按 [baseline.txt](mysql/baseline.txt) 在空库运行。最后一步写入 schema_baseline 标记。MySQL DDL 可隐式提交，初始化失败后先检查已写入的结构。已使用的数据库通过单独审阅的增量迁移更新。后续设计快照按[数据库归档约定](archive/README.md)维护。

| 文件 | 设计归属 | 表 |
| --- | --- | --- |
| [001](mysql/001_organization.sql) | A 组织 | `organization` |
| [002](mysql/002_account.sql) | A 账号及唯一管理员，E 认证主体 | `account`, `system_admin`, `engine_subject` |
| [003](mysql/003_relationship.sql) | A 成员、职责及代管 | `membership`, `admin_duty`, `organization_custody` |
| [004](mysql/004_approval.sql) | A 审批 | `approval_request`, `approval_step` |
| [005](mysql/005_email.sql) | A 共享地址占用、验证及匿名注册 | `email_claim`, `email_challenge`, `registration_verification_session` |
| [006](mysql/006_registration.sql) | A 应用登记、连接凭证、Logo 及实例 | `app_registration`, `app_logo`, `app_instance` |
| [007](mysql/007_grant.sql) | A 授权来源链 | `grant_source`, `grant_edge` |
| [008](mysql/008_authentication.sql) | E 密码、协议与签发 | `password_credential`, `oidc_client`, `signing_key`, `sso_session`, `oidc_authorization_request`, `authorization_code`, `refresh_family`, `refresh_token`, `token_issuance` |
| [009](mysql/009_credentials.sql) | E 凭据行动、再认证及限流 | `credential_action`, `reauth_proof`, `rate_limit_bucket` |
| [010](mysql/010_platform_access.sql) | A 应用主体、绑定、准入及平台会话 | `app_subject`, `issued_binding`, `admission`, `platform_login_transaction`, `management_session` |
| [011](mysql/011_delivery.sql) | A 流、水位、事件及对账 | `delivery_progress`, `outbox_event`, `app_event`, `reconcile_batch` |
| [012](mysql/012_mail_profile_audit.sql) | A 邮件、头像引用及审计 | `mail_delivery`, `avatar`, `audit_entry` |
| [013](mysql/013_receipts_recovery.sql) | A/E 操作回执、恢复及部署版本 | `operation_receipt`, `recovery_state`, `schema_baseline` |
| [MongoDB 001](mongo/001_avatar.js) | A 头像对象 | `avatar_blob` |

领域含义与表内版本见 [S-11](../.docs/S-11-领域数据与一致性设计.md)、[A-02](../backend/internal/authenticator/.docs/A-02-存储与事务设计.md)和 [E-01](../backend/internal/engine/.docs/E-01-认证引擎接入设计.md)。

登录名由平台分配，规范值采用 1–64 个 ASCII 小写字母、数字、点、下划线和连字符，以字母或数字开头。账号可没有邮箱占用行。已绑定地址和待切换地址可同时占用，地址本身全局唯一。事务持账号和地址锁后先释放旧绑定，再提升预留并更新绑定代次。邮箱验证会话可限定在有效期内提交一次申请并查询对应申请，重新验证时由用例重新授权查询已有申请。

指纹使用版本和摘要查找，按用途独立派生。密钥通过部署引用注入，签名表只存公钥。邮件行动使用限期加密信封，当面交付只持久化指纹。临时 SMTP 故障保留 pending 并重试。行动失效时销毁信封，需重新发送时由有权操作者发起新行动。普通回执、待发事件和审计 JSON 使用明确定义的脱敏字段。

服务端在共享事务中实现 [S-11](../.docs/S-11-领域数据与一致性设计.md) 的锁顺序、账号与会话代次核验、当前履职范围、授权来源树、条件核销及按序推进。活跃槽由核销或显式取消释放，回收过期槽时也按目标锁更新。续期时对原引用做当前范围和版本校验，唯一 previous_id 防止分叉。旧引用按幂等窗口及应用会话期限清理。认证链和发行记录按外键依赖及会话期限清理。恢复对照外部台账废弃旧凭据并切换流代次。

MongoDB 保存头像二进制。MySQL 的 avatar 表记录当前 blob_id 和版本，清除时保留空引用及版本。应用 Logo 受独立的 branding_version 和登记约束，归 MySQL。已有版本 2 的业务库应先备份并停止后端，随后由迁移账号执行 [候选人确认升级 SQL](mysql/migrations/003_candidate_confirmation.sql)，再核对 `schema_baseline.baseline_version=3`。版本 1 或缺少基线标记的库按实际结构审阅迁移。头像集合结构和提交顺序见 [MongoDB 头像存储](mongo/README.md)。

开发环境按[仓库首页](../README.md)启动并导入。生产使用独立迁移身份，运行身份只持有用例所需的数据权限。M1–M5 验证真实事务、协议、故障、性能及恢复。
