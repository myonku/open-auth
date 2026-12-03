export const EMPTY_ID = '00000000-0000-0000-0000-000000000000';

export interface Relation { id: string; organization_id: string; name: string; ancestor_path: string }
export interface Person { id: string; display_name: string; login_name: string; state: string; frozen: boolean; version: string }
export interface Me extends Person {
  email: string; phone: string; system_admin: boolean; base_id: string; navigation_scope: string;
  login_alias: string; kind: AccountKind;
  duties: Relation[]; memberships: Relation[];
}
export interface Organization { id: string; parent_id: string; name: string; kind: string; state: string; version: string }
export interface OrganizationDetail extends Organization {
  path: Organization[]; in_custody: boolean;
  bootstrap?: { id: string; state: string; candidate_accepted_at?: string };
}
export interface DirectoryNode extends Organization { has_children: boolean }
export interface OrganizationCandidate { id: string; name: string; ancestor_path: string; ambiguous: boolean }
export interface CursorPage<T> { data: T[]; next_cursor?: string }
export type DirectoryPage = CursorPage<DirectoryNode>;
export interface DutySummary { id: string; display_name: string }
export type AccountKind = 'standard' | 'cross_base';
export interface Member extends Person { membership_id: string; kind?: AccountKind; login_alias?: string; phone?: string; email?: string }
export interface MemberDetail extends Member { base_id: string; can_manage: boolean; activation_channel?: 'email' | 'in_person' }
export interface PendingActivation extends Person {
  kind: AccountKind; activation_state: string; channel?: string;
  mail_state?: 'pending' | 'sent' | 'cancelled' | 'failed'; action_expires_at?: string;
}
export interface RosterMember { id: string; display_name: string; email: string; state: string }
export interface RosterPage { data: RosterMember[]; next_cursor?: string }
export interface Approval {
  id: string; kind: string; state: string; organization: string; applicant: string; reason: string;
  version: string; side: string; step_org_id: string; can_accept: boolean; can_withdraw: boolean;
  can_decide: boolean; decision?: string; candidate_accepted_at?: string;
  steps?: { side: string; organization: string; decision?: string; decided_at?: string }[];
}
export interface Application {
  id: string; base_id: string; name: string; app_key: string; state: string; client_id: string; audience: string;
  base_name: string;
  version: string; has_logo: boolean; branding_version: string; redirect_uri?: string; ttl_seconds?: number;
  launch_uri?: string;
  sync_display_name: boolean; credential_version: string; oidc_secret_version: string;
}
export interface Source {
  id: string; upstream_id: string; registration_id: string; organization: string; organization_id: string;
  kind: string; active: boolean; can_revoke: boolean; active_descendants?: number;
}
export interface PersonalApplication {
  id: string; name: string; state: string; available: boolean; base_member: boolean; base_duty: boolean;
  quick_login: boolean;
  sources: { id: string; kind: string; organization: string }[];
}
export interface Result {
  id: string; state: string; operation_id?: string; secret_unavailable?: boolean; login_name?: string;
  action_code?: string; client_secret?: string; application_credential?: string;
  delivery?: {
    committed_events: number; materialized_events: number; delivered_events: number; acked_events: number;
    reconciled_events: number; unconfirmed_closed_events: number;
    mail?: { id: string; state: string; attempts: number; last_error_code?: string }[];
    pending_event_tasks?: string[];
  };
}

export interface Profile { display_name: string; phone: string | null; has_avatar: boolean; version: string }
export interface Delivery {
  state: string; credential_expires_at?: string; close_at?: string; stream_epoch: string;
  committed_seq: string; materialized_seq: string; delivered_seq: string; acked_seq: string;
  event_acked_seq: string; reconciled_seq: string;
  needs_reconcile: boolean; oldest_pending_at?: string; unconfirmed_closure: boolean;
  instances: { instance_name: string; last_heartbeat: string; credential_version: string; connected: boolean }[];
}
export const directoryPresets = ['administrative', 'production'] as const;
export type DirectoryPreset = typeof directoryPresets[number];
export interface ApplicationDirectoryPolicy {
  preset: DirectoryPreset | 'legacy'; permission: 'none' | 'mirror' | 'lookup'; local_accounts: 'disabled' | 'maintenance' | 'unmapped';
  scope_version: string; epoch: string; ready: boolean; root_ids: string[]; include_duties: boolean;
  snapshot_watermark?: string; source_ack: string; source_pending: string; acked_seq: string; delivered_seq: string;
  lag_seconds: number; last_ack_at?: string;
}
export interface AuditEntry {
  id: string; occurred_at: string; actor_id?: string; subject_id?: string; scope_org_id?: string;
  registration_id?: string; action: string; outcome: 'success' | 'denied' | 'error'; result_code: string;
  operation_id?: string; request_id?: string;
}

export function scoped(resource: string, organization: string, extra?: Record<string, string>) {
  const query = new URLSearchParams({ acting_org_id: organization, ...extra });
  return '/management/' + resource + '?' + query;
}
