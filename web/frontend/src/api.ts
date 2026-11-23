export const emptyID = "00000000-0000-0000-0000-000000000000";

const errorMessages: Record<string, string> = {
  SESSION_REQUIRED: "请重新登录后继续。",
  ACCESS_DENIED: "当前账号或履职范围无权执行此操作。",
  CONFLICT: "数据或申请状态已变化。请刷新后核对信息。",
  LAST_ADMINISTRATOR: "组织必须保留至少一位可履职的管理员。",
  INVALID_OR_EXPIRED: "凭据无效或已过期。请检查输入或重新申请。",
  INVALID_REQUEST: "请检查必填项和填写格式。",
  NOT_FOUND: "记录不存在或已不可用。",
  RATE_LIMITED: "操作过于频繁，请稍后重试。",
  DEPENDENCY_UNAVAILABLE: "服务暂时不可用。请保留当前页面并稍后重试。",
};

export class ApiError extends Error {
  constructor(readonly status: number, code: string, readonly requestID?: string) {
    super(errorMessages[code] ?? "操作暂时无法完成。");
  }
}

export async function api<T>(path: string, options?: { data: unknown; key: string }): Promise<T> {
  const csrf = document.cookie.split("; ").find((part) =>
    part.startsWith("open_auth_csrf=") || part.startsWith("__Host-open_auth_csrf="))?.split("=")[1] ?? "";
  const response = await fetch("/v1" + path, {
    credentials: "same-origin",
    cache: "no-store",
    ...(options && {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-CSRF-Token": csrf, "Idempotency-Key": options.key },
      body: JSON.stringify(options.data),
    }),
  });
  if (!response.ok) {
    const body = await response.json().catch(() => ({}));
    throw new ApiError(response.status, body.error?.code, body.request_id);
  }
  if (response.status === 204) return undefined as T;
  return response.json() as Promise<T>;
}

export type Relation = { id: string; organization_id: string; name: string };
export type Person = { id: string; display_name: string; login_name: string; state: string; frozen: boolean; version: string };
export type Me = Person & { email: string; phone: string; system_admin: boolean; base_id: string; duties: Relation[]; memberships: Relation[] };
export type Organization = { id: string; parent_id: string; name: string; kind: string; state: string; version: string };
export type Member = Person & { membership_id: string };
export type Request = {
  id: string; kind: string; state: string; organization: string; applicant: string; reason: string; version: string;
  side: string; step_org_id: string; can_accept: boolean; can_withdraw: boolean;
};
export type Application = { id: string; base_id: string; name: string; app_key: string; state: string; client_id: string; audience: string };
export type Source = { id: string; upstream_id: string; registration_id: string; organization: string; organization_id: string; kind: string; active: boolean };
export type Result = { id: string; state: string; secret_unavailable?: boolean; login_name?: string; action_code?: string; client_secret?: string; application_credential?: string };

export const labels: Record<string, string> = {
  base: "基地", department: "部门", subdepartment: "附属部门", group: "工作组",
  active: "有效", pending: "待处理", disabled: "已停用", frozen: "已冻结", draft: "待启用", archived: "已归档",
  approved: "已批准", rejected: "已拒绝", withdrawn: "已撤回", expired: "已过期", invalid: "已失效",
  register: "注册", bootstrap: "首任管理员邀请", join: "加入", leave: "退出", transfer: "调动",
  assign_child: "初次下派", resign: "卸任", source: "调出方", target: "接收方", superior: "上级",
  system: "系统管理员", root_distribution: "基地分发权", distribution: "组织分发权",
  org_use: "组织使用权", member_use: "个人使用权", paused: "已暂停", closed: "已注销",
};
