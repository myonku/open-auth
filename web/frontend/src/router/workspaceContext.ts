import { createContext, useContext } from 'react';
import { EMPTY_ID } from '../api/management';

export type Workspace =
  | { kind: 'personal'; actingOrgId: string; root: '/account' }
  | { kind: 'system'; actingOrgId: string; root: '/system' }
  | { kind: 'organization'; actingOrgId: string; root: string; name: string };

export const WorkspaceContext = createContext<Workspace>({ kind: 'personal', actingOrgId: EMPTY_ID, root: '/account' });

export const useWorkspace = () => useContext(WorkspaceContext);

export function orgPath(organization: string) {
  return '/orgs/' + organization;
}

export function isRecordId(value: string | null | undefined): value is string {
  return !!value && /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i.test(value) && value !== EMPTY_ID;
}
