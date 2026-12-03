# 应用组织目录消费者

目录消费者通过 `/v2/application/directory` 访问。每个行政类登记拥有独立的组织、人员、关系、目录 Inbox 和快照暂存页。在业务库安装目录表与安全事件 Inbox。同一登记的实例共用一个 MySQL 库，驱动以 UTC 解析时间。 [目录 DDL](schema.sql) · [安全事件 Inbox](../appinbox/schema.sql) · [业务库升级](../../schemas/README.md#业务库中的目录消费者基线)

行政类在独立任务中调用 `Consumer.Sync`，安全撤销轮询可同时推进。`Sync` 读取现行权限并逐页暂存同水位快照。遇到限流、断线或重启，从首个未持久化页接续。校验并原子安装后确认快照。增量按事件 ID 和序号持久应用后确认，其他实例可用同一进度接续。业务查询匹配当前授权代次和活动投影，以 `fresh_at` 核对最近观测的来源水位。超出业务时效时暂停依赖关系的写入或在线验证。

收到 `401 APP_CREDENTIAL_INVALID` 后，当前消费者通过 `CredentialRejected` 标记该凭证拒绝，业务实例应随即停用受影响的受保护操作，并用新凭证创建消费者。持当前凭证的实例可继续同一投影及快照进度。有效凭证确认撤权后清理镜像和暂存页，应用另行维护主体与历史业务记录的关联。

生产类应用可在权限 `lookup` 下调用 `Consumer.Lookup`，传精确的签发者及主体。业务端以 `iss`、`sub` 匹配稳定映射，按自身策略保存现场组织、岗位和人员。平台用户会话通过 OIDC 和 v2 Admit 建立，游离人员本地登录由应用配置及审计。 [目录 API](../internal/authenticator/.docs/api/AA-08-应用组织目录.md) · [会话规则](../appinbox/README.md)

## 两个试点

两个独立进程运行 `go -C backend run ./cmd/directory-pilot -listen 127.0.0.1:8091`，为生产试点使用另一回环端口。分别在空的业务库安装安全事件 Inbox、目录 Inbox 和试点表。系统管理员分别登记 `administrative` 与 `production`。回调地址匹配各自的 `PILOT_ORIGIN` 加 `/callback`，启用快登时将启动地址配置为 `PILOT_ORIGIN` 加 `/login`。授予考勤试点 `mirror`、生产试点 `lookup`。演示游离账号时给生产登记启用 `unmapped`。 [安全事件 DDL](../appinbox/schema.sql) · [目录 DDL](schema.sql) · [试点 DDL](../internal/directorypilot/schema.sql)

每个进程提供 `PILOT_MYSQL_DSN`、`PILOT_ORIGIN`、`PILOT_ISSUER`、`PILOT_PRESET`、`PILOT_INSTANCE`、`PILOT_REGISTRATION_ID`、`PILOT_CLIENT_ID`、`PILOT_CLIENT_SECRET`、`PILOT_APPLICATION_CREDENTIAL`、`PILOT_MAINTAINER` 及 `PILOT_MAINTAINER_PASSWORD`。维护账号仅在业务库首次创建。提交 JSON 的 POST 请求携带试点自己的 Origin。

试点在运行时核对登记预设，生产人员、组织和关系的写入在提交前再次校验授权版本。切换登记预设后，原实例拒绝依赖原预设的写入。启动新预设的试点时使用与该预设匹配的独立业务库。

| API | 验收用途 |
| --- | --- |
| `GET /login`、`GET /callback`、`GET /protected`、`POST /session/renew` | 验证真实 OIDC、一次性快登引用、v2 Admit、一对一映射及持久会话续期 |
| `POST /local/login`、`GET /ops/projection` | 登录独立维护账号，检查考勤镜像和预配人员 |
| `POST /organizations`、`POST /personnel`、`POST /personnel/import`、`POST /relations` | 生产现场主数据的维护入口。行政类禁止同类写入。 |
| `POST /personnel/{id}/map`、`POST /personnel/{id}/disable` | 显式绑定或停用游离人员，绑定时清理本地登录凭据及会话 |
| `POST /activities`、`GET /activities` | 验证现行关系驱动的考勤或现场记录及按主体保留的历史 |

验收在独立业务库使用真实回调。试点进程以回环地址运行，生产应用的认证策略、角色和数据保留由应用确定。 [隔离验收](../../deploy/testing.md)
