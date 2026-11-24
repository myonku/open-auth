export default {
  overview: {
    heading: '统一认证接入平台',
    description: '{{brand}} 为内部业务应用提供统一登录、应用准入和组织权限管理。',
    openOnboarding: '查看应用接入',
    capabilities: {
      singleSignOn: {
        title: '统一登录',
        description: '员工可用同一账号登录已获准的内部应用，支持登录名和已验证邮箱。',
      },
      admission: {
        title: '应用准入',
        description: '应用在建立业务会话前检查账号、组织与授权来源。',
      },
      organizations: {
        title: '组织管理',
        description: '员工发起组织申请，管理员按履职范围管理成员、审批和应用授权。',
      },
    },
  },
  onboarding: {
    flow: '接入流程',
    steps: {
      register: {
        title: '登记应用',
        description: '联系系统管理员登记应用与精确回调地址，领取接入凭证。',
      },
      singleSignOn: {
        title: '接入统一登录',
        description: '在应用后端接入 OIDC 授权码与 PKCE，分别保管客户端秘密与应用接入凭证。',
      },
      admission: {
        title: '校验应用准入',
        description: '在建立业务会话前检查准入资格，按接入协议处理会话续期和撤销。',
      },
    },
    documents: {
      title: '接入文档',
      draftVersion: '{{version}} 草案',
      noPublished: '暂无已发布的接入文档。',
      tableLabel: '文档表格',
      viewSource: '查看原文',
      empty: '文档暂时没有正文。',
    },
  },
} as const;
