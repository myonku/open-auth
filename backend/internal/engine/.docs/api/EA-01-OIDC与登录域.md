# EA-01 OIDC与登录域

领域契约 1.2 · 2026-11-30。对外经 G 固定路由，端点见 discovery。 [E-01](../E-01-认证引擎接入设计.md)

| 域能力 | 调用方/证明 | 成功与失败语义 |
| --- | --- | --- |
| discovery/JWKS | 公开读取 | 固定issuer、真实能力、公钥；无私钥或内网控制地址 |
| authorize | 浏览器，固定client/redirect、state/nonce、PKCE S256 | 登录或复用SSO后一次code；invalid redirect不跳输入URL |
| login | E 交互会话、登录名或已验证邮箱、密码及 CSRF | 验证密码/状态/epoch/限流，创建sid；未知标识和密码错误提示一致 |
| token | 后端client_secret_basic + code/verifier或refresh | G编排门禁，E执行协议；只释放A已绑定结果 |
| userinfo | 访问token | G先查A当前有效绑定，E只返回sub，非人员查询 |
| central logout | 当前sid、显式POST与CSRF | 终止当前sid及family；允许受控已登记回跳，无任意重定向 |

ID token用于登录身份验证，aud=client_id；访问token受众=本应用API。默认scope只有openid，不承诺email/profile/offline_access；刷新按受控client策略发放，不超过原中央截止。外部OAuth错误原生返回，业务API JSON规则不污染协议。

平台客户端尝试复用中央 SSO 会话时，引擎复核该会话的账号类型。遇到跨基地账号时，普通授权请求进入登录表单，`prompt=none` 返回 `login_required`。`prompt=login` 直接要求输入凭据。授权码兑换后仍由平台签发门禁校验账号资格。

`authorize` 只为已配置客户端的精确回调处理快登。`open_auth_launch` 要求 `prompt=none` 与 `oa_launch.` 前缀的绑定 nonce。网关提供验证后的平台会话引用，引擎在账号和客户端锁下核验中央会话、账号及客户端所属登记，并在签码事务中核销两分钟的指纹记录。缺失或不一致的会话、目标不符、引用到期或已消费时按静默授权失败处理。应用凭已验证 ID token 的完整 nonce 确认使用了该次引用。 [公开指南](../../../gateway/internal/public/integration/guide.md#从我的应用快速登录)

G专用内部能力：PrepareExchange、Exchange、QueryIssuanceStatus、验证凭据行动。Prepare不消费，Exchange必须重验；返回签发关联与实际响应摘要供G/A核对。不存在无门禁公开token入口或任意用户token签发能力。

PrepareExchange 在账号锁下校验协议输入，遇到通过客户端认证且已消费的刷新材料时提交 family 终止和审计。随后 Exchange 在同一锁顺序下重新读取码或刷新记录。Fosite Store 从这些行还原请求，消费、新后继、JWT 关联和审计由外层事务统一提交。Finalize 使用另一个事务核对实际签名、绑定、当前资格和代次。[隔离测试](../../../../../deploy/testing.md)
