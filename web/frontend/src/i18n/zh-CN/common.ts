export default {
  app: {
    title: '{{brand}} · 统一认证接入平台',
    description: '{{brand}} 是面向内部业务系统的统一认证接入平台。',
  },
  actions: {
    signIn: '登录',
    goToSignIn: '前往登录',
    back: '返回',
    backToOverview: '返回平台概览',
    backToAccount: '返回个人中心',
    close: '关闭',
    cancel: '取消',
    confirm: '确认',
    retry: '重试',
    refresh: '刷新',
    previousPage: '上一页',
    nextPage: '下一页',
    submitApplication: '提交申请',
  },
  fields: {
    email: '邮箱',
    displayName: '显示名',
    loginName: '登录名',
  },
  language: {
    label: '语言',
  },
  theme: {
    label: '颜色模式',
    system: '跟随系统',
    light: '浅色',
    dark: '深色',
  },
  dialog: {
    alertTitle: '提示',
    confirmTitle: '确认',
  },
  notification: {
    action: '操作',
  },
  feedback: {
    loading: '正在加载',
    loadingPage: '正在加载页面',
    recordUnavailable: '当前范围内找不到这条记录。',
    processing: '正在处理…',
    receiptPending: '提交结果待确认。可按原操作查询回执。',
    retryPending: '提交结果待确认。可按原请求重试。',
    checkReceipt: '查询操作回执',
    retrySubmit: '重试提交',
    staleRecord: '记录已更新，请重新核对后再提交。',
  },
} as const;
