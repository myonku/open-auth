export default {
  codes: {
    SESSION_REQUIRED: '请重新登录后继续。',
    ACCESS_DENIED: '当前账号或履职范围无权执行此操作。',
    CONFLICT: '数据或申请状态已变化。请刷新后核对信息。',
    LAST_ADMINISTRATOR: '组织必须保留至少一位可履职的管理员。',
    INVALID_OR_EXPIRED: '凭据无效或已过期。请检查输入或重新申请。',
    INVALID_REQUEST: '请检查必填项和填写格式。',
    NOT_FOUND: '记录不存在或已不可用。',
    RATE_LIMITED: '操作过于频繁，请稍后重试。',
    DEPENDENCY_UNAVAILABLE: '服务暂时不可用，请稍后重试。',
  },
  generic: '请求暂时无法完成。',
  connection: '暂时无法连接服务，请稍后再试。',
  withRequestId: '{{message}} 请求编号 {{requestId}}',
} as const;
