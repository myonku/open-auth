# OpenAuth 业务应用接入指南 v2

接入方可使用 v2 接口在隔离环境联调。行政考勤和生产人员管理试点均支持常规 OIDC 登录、快登和会话续期。

1. 向系统管理员提供应用名称、业务归属、完整 HTTPS 回调地址和登记预设。行政类选 `administrative`，生产类选 `production`。可准备 JPEG 或 PNG Logo，大小不超过 256 KiB，宽高各不超过 1024 像素。
2. 区分 OIDC 客户端秘密和平台应用凭证。两种凭据都保存在业务后端，独立轮换，排查问题时使用脱敏日志。
3. 从部署方获取固定 issuer，并读取其 OIDC 发现文档获取端点和 JWKS。实现授权码与 PKCE S256，校验 state、nonce、签名、aud、issuer 和有效期。
4. 登录后由业务后端调用 `POST /v2/application/admissions`。为每次准入生成 `Idempotency-Key`，同一次请求重试沿用原键。用 issuer 与 sub 找到或创建本地用户，应用自行管理本地角色和权限。续期通过 `POST /v2/application/admissions/renew` 的 JSON `admission_ref` 提交原引用。
5. 启动时先发认证心跳，然后按服务端返回的间隔续报。轮询默认每 2 秒，积压时可立即读取下一批。多实例使用同一个持久 Inbox 和撤销界限，以同一逻辑消费者推进进度。每个受保护入口都按原准入水位读取共享界限。持久应用连续批次后再确认。
6. 重连和日常运行时定期核对进度，最长每 24 小时。超出重放窗口时取得完整快照，持久应用后确认快照，再从下一序号继续。暂时失联时原会话运行至已有截止，新增准入和续期等待在线确认。收到 `401 APP_CREDENTIAL_INVALID` 时，持该值的实例立即停止受保护访问。
7. 更新 Logo 时先读取本登记的展示资料及 ETag，再提交图片和 If-Match。未提供或清除 Logo 时使用默认图标。

首次联调覆盖准入、正常和即时撤销、凭证轮换、重复交付、超窗补偿及原会话截止。以两个独立监听实例的受保护 API 响应确认共享界限生效。

## 从我的应用快速登录

1. 向系统管理员提供应用后端的独立 HTTPS 启动地址。该地址按登记配置，回调地址仍按原 OIDC 客户端配置。启动地址可包含应用自己的固定查询字段，`open_auth_launch` 由平台追加。
2. 应用启动入口取唯一的 `open_auth_launch` 引用，并为浏览器保存一个短时、一次性的 OIDC 事务，其中包含独立的随机 state、PKCE verifier 及完整 nonce。生成至少 16 字节的随机 nonce 材料，按下方公式绑定启动引用。生产应用的事务 Cookie 使用 HttpOnly、Secure、SameSite=Lax 和限定期限。

   `nonce = "oa_launch." + base64url_no_pad(SHA256(UTF8(open_auth_launch))) + "." + base64url_no_pad(random_bytes)`

3. 以顶层浏览器导航发起授权码流程。传入 `prompt=none`、`open_auth_launch`、该应用登记的 client_id 和精确 redirect_uri、`scope=openid`、state、完整 nonce 和 S256 challenge。授权入口在同一平台及中央会话仍有效且一致时才核销引用。引用有效期为两分钟。 [OIDC Core 授权码流程](https://openid.net/specs/openid-connect-core-1_0.html#CodeFlowAuth) · [PKCE S256](https://www.rfc-editor.org/rfc/rfc7636.html#section-4.2)
4. 回调先校验并消费本地 state，随后精确换码。验证 ID token 的签名、issuer、aud、到期时间与完整 nonce。调用 `POST /v2/application/admissions`，核对返回的 issuer、sub 和本登记 ID，再按 issuer 与 sub 建立新的本地会话。存在先前业务会话时，本次快登的成功身份以本次验证的结果为准。
5. 收到 `login_required` 或遇到换码、身份验证、准入失败时，结束本次事务并显示失败。可链接回平台 `/platform/login?return=%2Faccount%2Fapplications`，用户登录后重新发起。禁用带查询参数的访问日志与外部 Referer，启动引用、授权码、令牌及应用秘密都按各自的协议边界保管。未启用快登的登记继续使用业务应用的常规登录。

联调通过应用的受保护接口与已提交准入核对主体。覆盖已有其他业务会话、换号、过期、重放、换登记和发起后撤权。跨基地账号使用常规业务入口。

接口细节见 [v2 业务应用接入协议](/v2/public/integration/protocol.md)。

## 按需接入组织目录

1. 与系统管理员确定登记预设、目录用途、获准组织根及所需字段。行政类可镜像组织、人员及直属关系，管理职责须另获授权。生产类默认通过 OIDC 和 Admit 映射人员，获准后可按已知主体预配。
2. 行政应用在独立业务库逐页暂存同水位快照，完整校验后原子安装，按提交顺序幂等应用变更组。人员离开授权范围时移除其活动镜像，按稳定本地键保留历史。镜像组织和人员关系由同步维护，独立维护账号用于运维。
3. 生产应用维护现场组织、岗位与成员。依赖生产预设的写入在提交前核对现行登记。已映射账号通过 OIDC 和 v2 准入建立会话。游离人员可作为业务记录，登记启用其本地登录时由应用认证和审计。绑定现有游离账号需要显式确认。
4. 为目录和安全事件运行独立的同步任务。目录等待重建或超出时效时暂停依赖现行关系的写入，或逐次在线核验。以持久投影、已确认水位和真实业务响应验证恢复。 [应用组织目录协议](/v2/public/integration/protocol.md#应用组织目录)
