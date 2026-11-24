export const EMPTY_ID = '00000000-0000-0000-0000-000000000000';

export interface Relation { id: string; organization_id: string; name: string }
export interface Person { id: string; display_name: string; login_name: string; state: string; frozen: boolean; version: string }
export interface Me extends Person { email: string; phone: string; system_admin: boolean; base_id: string; duties: Relation[]; memberships: Relation[] }
export interface Organization { id: string; parent_id: string; name: string; kind: string; state: string; version: string }
export interface Member extends Person { membership_id: string }
export interface Approval {
  id: string; kind: string; state: string; organization: string; applicant: string; reason: string;
  version: string; side: string; step_org_id: string; can_accept: boolean; can_withdraw: boolean;
}
export interface Application { id: string; base_id: string; name: string; app_key: string; state: string; client_id: string; audience: string }
export interface Source { id: string; upstream_id: string; registration_id: string; organization: string; organization_id: string; kind: string; active: boolean }
export interface Result {
  id: string; state: string; operation_id?: string; secret_unavailable?: boolean; login_name?: string;
  action_code?: string; client_secret?: string; application_credential?: string;
}

export function scoped(resource: string, organization: string, extra?: Record<string, string>) {
  const query = new URLSearchParams({ acting_org_id: organization, ...extra });
  return '/management/' + resource + '?' + query;
}
