# OpenAuth 业务应用接入协议 v1

状态为设计稿。本文描述计划提供的业务接入能力，已交付的公开文档路径见末节。

## 客户端和身份

首期面向有服务端的内部 Web 应用。每个有效登记绑定一个 OIDC 客户端和一个访问受众。业务后端应分别保管 OIDC 客户端秘密和平台应用凭证。客户端秘密用于 OAuth token 端点的 client_secret_basic。应用凭证仅代表本登记，通过 HTTPS Authorization Bearer 请求平台业务接口。

浏览器使用授权码流程和 PKCE S256。登记的回调地址精确匹配，业务后端生成并校验 state、nonce 和 PKCE。ID token 结合客户端受众用来验证登录，访问令牌用于目标应用 API 和首次 Admit。应用不能仅凭应用凭证或 ID token 建立用户业务会话。

## 准入与会话

| 设计路径 | 业务后端提交 | 结果 |
| --- | --- | --- |
| POST /v1/application/heartbeat | 当前应用凭证、实例标识 | 当前凭证版本、服务端时间和截止。仅有效心跳可延长应用凭证时间 |
| POST /v1/application/admissions | 当前应用凭证及独立用户访问令牌 | issuer、sub、registration_id、stream_epoch、admitted_seq、准入引用及截止 |
| POST /v1/application/admissions/{ref}/renew | 当前应用凭证及未过期的原准入引用 | 当前资格允许时的新判定及截止 |
| GET /v1/application/branding | 当前应用凭证 | 本登记展示名称、是否有 Logo 及 branding_version |
| PUT /v1/application/branding/logo | 当前应用凭证、If-Match、Idempotency-Key、图片 | 替换本登记的 Logo，返回新版本 |
| DELETE /v1/application/branding/logo | 当前应用凭证、If-Match、Idempotency-Key | 清除本登记的 Logo |

业务用户通过 issuer 与 sub 的组合建立稳定映射。共享业务会话需保留原准入水位和绝对期限，并处理连续撤销事件与对账。即时撤销作用于早于撤销水位的会话。断开平台时暂停新登录和续期，既有会话使用原截止且继续执行已知撤销。明确拒绝应用凭证时拒绝该凭证下的受保护访问。

Logo 是可选展示资源。PUT 上传 JPEG 或 PNG 二进制，限制 256 KiB、宽高各 1024 像素，平台验证并重编码。GET 返回与 branding_version 对应的强 ETag。更新和删除使用该值作为 If-Match。并发版本冲突返回 412，缺少前置条件返回 428。平台按当前应用凭证解析目标登记，应用无需提交登记标识或图片 URL。

## 公开文档

- [v1 文档目录](/v1/public/integration)
- [v1 接入指南](/v1/public/integration/guide.md)
