export const messageReadEvent = 'open-auth-message-read';

export interface Message {
  id: string;
  request_id: string;
  kind: 'approval' | 'invitation' | 'result';
  request_kind: string;
  organization: string;
  side?: string;
  step_org_id: string;
  result_state?: string;
  created_at: string;
  read_at?: string;
}
