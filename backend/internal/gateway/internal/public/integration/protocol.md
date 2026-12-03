# OpenAuth 业务应用接入协议 v2

应用 API 位于 `/v2/application`，公开文档位于 `/v2/public/integration`。OIDC 端点通过部署的 issuer 发现。旧应用 API、旧公开文档及使用路径参数的续期请求返回 404。

## 客户端和身份

首期面向有服务端的内部 Web 应用。每个有效登记绑定一个 OIDC 客户端和一个访问受众。业务后端应分别保管 OIDC 客户端秘密和平台应用凭证。客户端秘密用于 OAuth token 端点的 client_secret_basic。应用凭证仅代表本登记，通过 HTTPS Authorization Bearer 请求平台业务接口。

浏览器使用授权码流程和 PKCE S256。登记的回调地址精确匹配，业务后端生成并校验 state、nonce 和 PKCE。ID token 结合客户端受众用来验证登录，访问令牌用于目标应用 API 和首次 Admit。应用不能仅凭应用凭证或 ID token 建立用户业务会话。

## 可选快速登录

启用快登的应用在自身启动入口接收 `open_auth_launch`，在 `/oidc/authorize` 同时提交 `prompt=none` 和与引用绑定的 nonce。回调查码后，业务后端调用 v2 `Admit`。 [接入指南](/v2/public/integration/guide.md#从我的应用快速登录)

## 准入与会话

| 路径 | 业务后端提交 | 结果 |
| --- | --- | --- |
| POST /v2/application/heartbeat | 当前应用凭证，JSON `instance_name` | 本登记与代次、凭证版本和截止、服务端时间和心跳间隔 |
| POST /v2/application/admissions | 当前应用凭证，必填 `Idempotency-Key`，JSON `access_token` 和可选 `ttl_seconds` | issuer、sub、registration_id、stream_epoch、admitted_seq、admission_ref、confirmed_at、expires_at |
| POST /v2/application/admissions/renew | 当前应用凭证，JSON `admission_ref` 传未过期原引用 | 当前资格允许时的新判定、引用及截止 |
| GET /v2/application/status | 当前应用凭证 | 连接、实例和交付进度 |
| GET /v2/application/subjects/{sub} | 当前应用凭证与已准入主体 | 当前资格、即时撤销界限和获准的展示字段 |
| GET /v2/application/branding | 当前应用凭证 | 本登记展示名称、是否有 Logo 及 branding_version |
| PUT /v2/application/branding/logo | 当前应用凭证、If-Match、Idempotency-Key、图片 | 替换本登记的 Logo，返回新版本 |
| DELETE /v2/application/branding/logo | 当前应用凭证、If-Match、Idempotency-Key | 清除本登记的 Logo |

业务用户通过 issuer 与 sub 的组合建立稳定映射。共享业务会话需保留原准入水位和绝对期限，并处理连续撤销事件与对账。即时撤销作用于早于撤销水位的会话。断开平台时暂停新登录和续期，既有会话使用原截止且继续执行已知撤销。明确拒绝应用凭证时拒绝该凭证下的受保护访问。

首次准入要求一个 `Idempotency-Key`，由 8 至 128 个 ASCII 字母、数字、点、下划线或短横线组成。缺少或无效时返回 `400 INVALID_REQUEST`。重试仍验证凭证、用户证明和当前资格，同登记同键同输入复用原准入引用及截止。当前资格允许时，同键更改输入返回 `409 IDEMPOTENCY_CONFLICT`。显示名按当前字段授权返回。

Logo 是可选展示资源。PUT 上传 JPEG 或 PNG 二进制，限制 256 KiB、宽高各 1024 像素，平台验证并重编码。GET 返回与 branding_version 对应的强 ETag。更新和删除使用该值作为 If-Match。并发版本冲突返回 412，缺少前置条件返回 428。平台按当前应用凭证解析目标登记，应用无需提交登记标识或图片 URL。

## 事件与对账

全部请求使用当前登记凭证。所有水位、版本和序号用十进制字符串。安全事件载荷版本为 1，独立于 HTTP 接入版本。事件包含 `event_id`、`registration_id`、`stream_epoch`、`seq`、`type`、`committed_at` 和 `scope`。作用范围为 `subject` 或 `registration`。即时撤销携带 `instant_cutoff`，业务入口拒绝使用早于相应界限的准入。普通资格变化由平台在新准入和续期时判定。消费者遇到未知事件类型或安全版本时停止确认。

| 路径 | JSON 输入 | 结果 |
| --- | --- | --- |
| POST /v2/application/events/pull | `stream_epoch`、`acked_seq`，可选 `limit`（最多 100） | 普通交付与对账水位、已物化的连续事件 |
| POST /v2/application/events/ack | `stream_epoch`、`seq` | 确认已持久处理的连续末序号 |
| POST /v2/application/events/reconcile | 首次传 `reason`（initialize、reconnect、scheduled 或 gap），续页传 `snapshot_ref`、`offset` | 15 分钟同水位快照，含登记和主体级界限及当前资格；`next_offset` 缺省表示末页 |
| POST /v2/application/events/reconcile/ack | `snapshot_ref` | 确认完整持久应用的快照，从 `watermark+1` 继续领取 |

普通事件重放窗口为 7 天。收到 `409 RECONCILE_REQUIRED` 重新同步基线。超窗后，完整快照的确认可越过仍失败的物化任务，平台保留原任务及失败记录。`reconciled_seq` 表示确认的快照水位，`event_acked_seq` 表示普通确认水位。以 `acked_seq` 读取有效续传位置，升级前已记录的位置也计入该值。收到 `409 STALE_EPOCH` 时先重新认证心跳，再按新代次取得基线。重复拉取或确认可以安全重试。

HTTP 401 中只有 `APP_CREDENTIAL_INVALID` 要求对应凭证的实例立即停止受保护访问。首次准入的用户证明无效返回 `401 USER_PROOF_INVALID`。当前资格不允许、跨登记或准入引用失效返回 `403 ACCESS_DENIED`。依赖故障返回 `503 DEPENDENCY_UNAVAILABLE`，服务端请求超时返回 `504 DEADLINE_EXCEEDED`。

## 应用组织目录

登记时显式选择 `administrative` 或 `production`。目录按登记单独授权。使用当前平台应用凭证读取 `GET /v2/application/directory/status`，确认 `preset`、`permission`、授权版本和目录代次。目录读取和确认按当前登记、权限、组织根及恢复代次校验。

| 能力 | 请求与结果 |
| --- | --- |
| 生产类精确核验 | `POST /v2/application/directory/lookup` 提交已知 `iss` 与 `sub`，返回该主体、状态与冻结标记。范围外或无记录返回 404。 |
| 行政类快照 | `POST /v2/application/directory/snapshots` 提交当前 `epoch`。使用返回的代次及零基页号调用 `/snapshots/page`。全部页通过校验并持久安装后调用 `/snapshots/ack`。 |
| 行政类增量 | `POST /v2/application/directory/events/pull` 提交已确认快照的 `epoch`，返回可见的连续变更组。持久应用后把批次 `receipt` 和 `epoch` 提交给 `/events/ack`。 |

行政快照中组织包含可见父节点，授权边界的父 ID 为 null。人员以 `iss` 与 `sub` 标识，含显示名、状态与冻结标记。镜像关系由有效直属关系和明确获准的职责组成。变更组中组织按 ID 更新，人员及其获准关系整组替换。`person: null` 清除该稳定身份的活动镜像。应用历史使用原来的本地人员键。快照有效期 30 分钟，每页最多 100 条。来源日志保留 7 天，增量每次最多 25 组，非空批次的签封回执有效期 15 分钟。

有效凭证可读取暂停状态。暂停期间数据读取及确认返回 `403 ACCESS_DENIED`。收到 `401 APP_CREDENTIAL_INVALID` 的实例停止凭该值访问，持当前凭证的实例可继续使用共享进度。以有效凭证确认授权已撤销后清理活动投影和快照暂存页。

快照页逐页暂存，收到 `429 RATE_LIMITED` 或断线、重启时，从同一有效代次的首个未持久化页恢复。遇到 `STALE_EPOCH` 或 `RECONCILE_REQUIRED` 时停用旧投影并核对当前权限，取得新的完整快照。目录和安全事件各自确认，映射人员的 OIDC、Admit、续期和即时撤销按上文执行。

## 公开文档

- [v2 文档目录](/v2/public/integration)
- [v2 接入指南](/v2/public/integration/guide.md)
