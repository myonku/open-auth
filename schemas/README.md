# OpenAuth 数据库基线

MySQL 基线版本 10。DDL 使用 MySQL 8.4 / InnoDB，按 [baseline.txt](mysql/baseline.txt) 在空库运行。最后一步写入 schema_baseline 标记。MySQL DDL 可隐式提交，初始化失败后先检查已写入的结构。已使用的数据库通过单独审阅的增量迁移更新。后续设计快照按数据库归档约定维护。 [归档约定](archive/README.md)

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
| [014](mysql/014_application_delivery.sql) | A M3 登记版本、准入幂等、对账状态和审计检索 | 扩展 `app_registration`、`reconcile_batch`、`admission`，增加索引 |
| [015](mysql/015_acceptance_recovery.sql) | A 头像归属、事件恢复和计划注销回执 | `avatar_storage_owner`、`outbox_event`、`delivery_progress`、`operation_receipt`、`admission` |
| [016](mysql/016_cross_base_accounts.sql) | A 账号类型与归属约束 | `account.kind`，跨基地账号的 `home_base_id` 为空 |
| [017](mysql/017_platform_messages.sql) | A 站内审批通知 | `platform_notification_event`、`platform_message` |
| [018](mysql/018_application_launch.sql) | A 启动地址、E 快登绑定与核销 | `app_registration.launch_uri`、`oidc_launch_context` |
| [019](mysql/019_login_identifiers.sql) | A 登录名和别名共享命名空间 | `login_identifier`、登录名维护触发器 |
| [020](mysql/020_application_directory.sql) | A 登记目录授权、事务日志与进度 | `app_directory`、`directory_clock`、`directory_outbox`、`app_directory_snapshot`、`app_directory_page` |
| [MongoDB 001](mongo/001_avatar.js) | A 头像对象 | `avatar_blob` |
| [MongoDB 002](mongo/002_avatar_storage_owner.js) | A 双库配对与清理范围 | `avatar_storage_owner`、`avatar_blob.dataset_id` |

领域含义与表内版本见 [S-11](../.docs/S-11-领域数据与一致性设计.md)、[A-02](../backend/internal/authenticator/.docs/A-02-存储与事务设计.md)和 [E-01](../backend/internal/engine/.docs/E-01-认证引擎接入设计.md)。

登录名由平台分配，规范值采用 1–64 个 ASCII 小写字母、数字、点、下划线和连字符，以字母或数字开头。账号可没有邮箱占用行。已绑定地址和待切换地址可同时占用，地址本身全局唯一。事务持账号和地址锁后先释放旧绑定，再提升预留并更新绑定代次。邮箱验证会话可限定在有效期内提交一次申请并查询对应申请，重新验证时由用例重新授权查询已有申请。

指纹使用版本和摘要查找，按用途独立派生。密钥通过部署引用注入，签名表只存公钥。邮件行动使用限期加密信封，当面交付只持久化指纹。临时 SMTP 故障保留 pending 并重试。行动失效时销毁信封，需重新发送时由有权操作者发起新行动。普通回执、待发事件和审计 JSON 使用明确定义的脱敏字段。

服务端在共享事务中实现 [S-11](../.docs/S-11-领域数据与一致性设计.md) 的锁顺序、账号与会话代次核验、当前履职范围、授权来源树、条件核销及按序推进。活跃槽由核销或显式取消释放，回收过期槽时也按目标锁更新。续期时对原引用做当前范围和版本校验，唯一 previous_id 防止分叉。旧引用按幂等窗口及应用会话期限清理。认证链和发行记录按外键依赖及会话期限清理。恢复对照外部台账废弃旧凭据并切换流代次。

MongoDB 保存头像二进制。MySQL 的 avatar 表记录当前 blob_id 和版本，清除时保留空引用及版本。应用 Logo 受独立的 branding_version 和登记约束，归 MySQL。头像集合结构和提交顺序见 [MongoDB 头像存储](mongo/README.md)。

## 从已有基线升级

1. 备份并停止后端。检查 `schema_baseline.baseline_version` 及目标库身份。版本 2 先执行 [003 候选人确认迁移](mysql/migrations/003_candidate_confirmation.sql)，核对版本变为 3。
2. 对版本 3 执行 [014 应用交付迁移](mysql/014_application_delivery.sql)。旧登记的管理版本从 `1` 开始，既有凭证、头像引用、审计、待发事件、准入引用及水位保留。
3. 对版本 4 执行 [015 验收恢复迁移](mysql/015_acceptance_recovery.sql)，核对版本为 5。旧确认水位作为续传依据保留，仍可证明的快照确认和普通交付各自迁入，普通确认从升级后开始单独记录。迁移为已注销登记补齐有成功终态审计的计划注销回执。旧待发事件的主体可见性由同登记同代次、早于事件序号的准入证明判定。若已发现升级前物化的错误空水位，用受影响登记的对账结果同步权威撤销界限。
4. 对版本 5 执行 [016 跨基地账号迁移](mysql/016_cross_base_accounts.sql)，核对版本为 6。既有账号通过数据库默认值标记为 `standard`，包括唯一系统管理员。登录名、主体、密码和组织关系沿用既有记录。
5. 对版本 6 执行 [017 站内消息迁移](mysql/017_platform_messages.sql)，核对版本为 7。现有申请仍可查询待办。通知从升级后的业务变化开始生成。
6. 对版本 7 执行 [018 应用启动迁移](mysql/018_application_launch.sql)，核对版本为 8。既有登记的启动地址初始为空，原回调地址及登记版本保留。
7. 版本 8 执行 [019](mysql/019_login_identifiers.sql)，核对版本 9 及稳定登录名全部登记，初始别名为空。迁移身份需要创建触发器权限。
8. 版本 9 执行 [020](mysql/020_application_directory.sql)，核对版本 10 及既有登记默认预设 `legacy`。逐项核对原主体、应用绑定和 v1 交付水位。
9. 按 MongoDB 初始化流程核对头像存储配对，再启动配套后端。DDL 中断时按实际完成的表、触发器、索引和版本前向补齐。 [MongoDB 初始化](mongo/README.md) · [接入协议](../backend/internal/gateway/internal/public/integration/protocol.md)

### P-06 配套发布与回退

1. v2 沿用基线 10。基线 8 先执行 019 和 020，按原升级流程确认主体、账号绑定、事件水位及头像配对，再使用基线 10 的 v1 构建处置既有登记。空库直接执行当前迁移清单。
2. 使用候选二进制运行 `open-auth check-application-cutover -config <path>`。命令只读取目标 MySQL，返回登记 ID、应用键、状态、预设、已记录实例数、最近心跳与 `blocks_cutover`。发现未分类的非终态登记时退出码为 1。核对历史心跳，并与部署方确认实际客户端及维护窗口。用 v1 控制台逐项配置留用登记的明确预设，按需批准目录及本地策略，或按原流程注销登记。已注销的 `legacy` 标记保留用于审计。
3. 发布窗口停止旧试点和入口，保留基线 10 的旧网关、前端、试点二进制与配置，以及平台、头像和业务库配对备份及部署密钥引用。用候选构建再次预检，确认退出码为 0。按新路径发布 v2 构建并启动网关。为留用试点重发应用凭证，以 v2 完成登录、快登、准入、续期及同步验证后开放流量。 [入口路径与代理](../.docs/S-08-工程布局与部署单元.md#5-发布观测与恢复)
4. 回退时隔离入口和任务，停止新试点并使在途快登失效。在独立库恢复原备份与头像配对，用原 issuer 和对应基线 10 的 v1 网关、前端、试点核对主体、待发记录和确认位置。已接流量时先推进外部恢复代次，按台账重放备份后的冻结、注销及凭证重发。核对旧凭证、旧会话及历史业务权限，安全消费者完成补偿后再开放入口。切回 v2 时按恢复代次及现行授权重新核对目录。 [全局恢复策略](../.docs/S-08-工程布局与部署单元.md#5-发布观测与恢复) · [隔离验收](../deploy/testing.md#p-06-验收)

### 业务库中的目录消费者基线

平台使用 MySQL 基线 10。目录消费者的快照暂存表 `open_auth_directory_snapshot_stage` 安装在独立应用数据库，主键由登记、快照代次和页号组成。新业务库执行完整的目录及安全事件 Inbox DDL。

已有目录业务库先停消费者并备份，再重新执行 [目录消费者 DDL](../backend/appdirectory/schema.sql)。该脚本可重复执行并补建暂存表。核对新增表和原活动投影、Inbox 及确认位置后，启动配套消费者。部署仍使用同一登记和业务库时，从原位置续传。 [消费者与试点](../backend/appdirectory/README.md)

### P-05 配套发布与回退

1. 停止旧进程并保留基线 6 的备份、头像配对、部署秘密、旧网关和完整静态目录。逻辑导出可使用 `mysqldump --single-transaction --hex-blob --no-tablespaces DB_NAME`，保留二进制 ID、摘要和公钥材料的原字节。核对备份可以导入隔离库。
2. 执行 017、018。确认基线 8 及已存在账号、组织、应用、审批和水位。部署配套构建并验证就绪、登录返回、新查询接口及浏览器操作。
3. 若需回退，关闭新进程与快登入口。在另一个隔离库导入基线 6 的备份，核对配对存储和部署秘密，启动原版配套构建。确认就绪、管理员主体、登录回跳和原书签。旧网关校验基线 6，单独切换二进制无法完成回退。
4. 已开放写入时按恢复规程核对备份后的账号代次、冻结、注销、凭证变更和交付状态。确认恢复代次和应用重连条件后再切流。 [发布与恢复](../.docs/S-08-工程布局与部署单元.md#5-发布观测与恢复)

版本 1 或缺少基线标记的库需要按实际结构审阅迁移。业务应用将 [共享 Inbox 的 DDL](../backend/appinbox/schema.sql) 安装在自身数据库。

开发环境按[仓库首页](../README.md)启动并导入。生产使用独立迁移身份，运行身份只持有用例所需的数据权限。M1–M5 验证真实事务、协议、故障、性能及恢复。
