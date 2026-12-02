# OpenAuth 业务应用接入协议 v1

状态为设计稿。本文记录 M3 已实现的 v1 接口。发布前继续验证容量、故障恢复和部署兼容。

## 客户端和身份

首期面向有服务端的内部 Web 应用。每个有效登记绑定一个 OIDC 客户端和一个访问受众。业务后端应分别保管 OIDC 客户端秘密和平台应用凭证。客户端秘密用于 OAuth token 端点的 client_secret_basic。应用凭证仅代表本登记，通过 HTTPS Authorization Bearer 请求平台业务接口。

浏览器使用授权码流程和 PKCE S256。登记的回调地址精确匹配，业务后端生成并校验 state、nonce 和 PKCE。ID token 结合客户端受众用来验证登录，访问令牌用于目标应用 API 和首次 Admit。应用不能仅凭应用凭证或 ID token 建立用户业务会话。

## 可选快速登录

启用快登的应用在自身启动入口接收 `open_auth_launch`，在 `/oidc/authorize` 同时提交 `prompt=none` 和与引用绑定的 nonce。授权码的回调、换码和 `Admit` 仍按 v1 执行。平台发起接口、平台 Cookie 和站内消息为控制台能力，业务应用只接收启动引用。 [接入指南](/v1/public/integration/guide.md#从我的应用快速登录)

## 准入与会话

| 路径 | 业务后端提交 | 结果 |
| --- | --- | --- |
| POST /v1/application/heartbeat | 当前应用凭证，JSON `instance_name` | 本登记与代次、凭证版本和截止、服务端时间和心跳间隔 |
| POST /v1/application/admissions | 当前应用凭证，JSON `access_token`，可选 `ttl_seconds`，新客户端提交 `Idempotency-Key` | issuer、sub、registration_id、stream_epoch、admitted_seq、admission_ref、confirmed_at、expires_at |
| POST /v1/application/admissions/renew | 当前应用凭证，JSON `admission_ref` 传未过期原引用 | 当前资格允许时的新判定、引用及截止 |
| POST /v1/application/admissions/{ref}/renew | v1 兼容路径，当前应用凭证和路径引用，无请求体或查询参数 | 与请求体续期共享结果 |
| GET /v1/application/status | 当前应用凭证 | 连接、实例和交付进度 |
| GET /v1/application/subjects/{sub} | 当前应用凭证与已准入主体 | 当前资格、即时撤销界限和获准的展示字段 |
| GET /v1/application/branding | 当前应用凭证 | 本登记展示名称、是否有 Logo 及 branding_version |
| PUT /v1/application/branding/logo | 当前应用凭证、If-Match、Idempotency-Key、图片 | 替换本登记的 Logo，返回新版本 |
| DELETE /v1/application/branding/logo | 当前应用凭证、If-Match、Idempotency-Key | 清除本登记的 Logo |

业务用户通过 issuer 与 sub 的组合建立稳定映射。共享业务会话需保留原准入水位和绝对期限，并处理连续撤销事件与对账。即时撤销作用于早于撤销水位的会话。断开平台时暂停新登录和续期，既有会话使用原截止且继续执行已知撤销。明确拒绝应用凭证时拒绝该凭证下的受保护访问。

v1 继续接受无 `Idempotency-Key` 的首次准入。无键请求无重试去重。有键时使用 8–128 个 ASCII 字母、数字、点、下划线或短横线。重试仍验证凭证、用户证明和当前资格，同登记同键同输入复用原准入引用及截止，不同输入返回 `409 IDEMPOTENCY_CONFLICT`。显示名按当前字段授权返回。

Logo 是可选展示资源。PUT 上传 JPEG 或 PNG 二进制，限制 256 KiB、宽高各 1024 像素，平台验证并重编码。GET 返回与 branding_version 对应的强 ETag。更新和删除使用该值作为 If-Match。并发版本冲突返回 412，缺少前置条件返回 428。平台按当前应用凭证解析目标登记，应用无需提交登记标识或图片 URL。

## 事件与对账

全部请求使用当前登记凭证。所有水位、版本和序号用十进制字符串。事件版本为 1，包含 `event_id`、`registration_id`、`stream_epoch`、`seq`、`type`、`committed_at` 和 `scope`。作用范围为 `subject` 或 `registration`。即时撤销携带 `instant_cutoff`，业务入口拒绝使用早于相应界限的准入。普通资格变化由平台在新准入和续期时判定。消费者遇到未知事件类型或安全版本时停止确认。

| 路径 | JSON 输入 | 结果 |
| --- | --- | --- |
| POST /v1/application/events/pull | `stream_epoch`、`acked_seq`，可选 `limit`（最多 100） | 普通交付与对账水位、已物化的连续事件 |
| POST /v1/application/events/ack | `stream_epoch`、`seq` | 确认已持久处理的连续末序号 |
| POST /v1/application/events/reconcile | 首次传 `reason`（initialize、reconnect、scheduled 或 gap），续页传 `snapshot_ref`、`offset` | 15 分钟同水位快照，含登记和主体级界限及当前资格；`next_offset` 缺省表示末页 |
| POST /v1/application/events/reconcile/ack | `snapshot_ref` | 确认完整持久应用的快照，从 `watermark+1` 继续领取 |

普通事件重放窗口为 7 天。收到 `409 RECONCILE_REQUIRED` 重新同步基线。超窗后，完整快照的确认可越过仍失败的物化任务，平台保留原任务及失败记录。`reconciled_seq` 表示确认的快照水位，`event_acked_seq` 表示普通确认水位。以 `acked_seq` 读取有效续传位置，升级前已记录的位置也计入该值。收到 `409 STALE_EPOCH` 时先重新认证心跳，再按新代次取得基线。重复拉取或确认可以安全重试。

HTTP 401 中只有 `APP_CREDENTIAL_INVALID` 要求对应凭证的实例立即停止受保护访问。首次准入的用户证明无效返回 `401 USER_PROOF_INVALID`。当前资格不允许、跨登记或准入引用失效返回 `403 ACCESS_DENIED`。依赖故障返回 `503 DEPENDENCY_UNAVAILABLE`，服务端请求超时返回 `504 DEADLINE_EXCEEDED`。

## 公开文档

- [v1 文档目录](/v1/public/integration)
- [v1 接入指南](/v1/public/integration/guide.md)
