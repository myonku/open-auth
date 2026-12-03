import { EMPTY_ID } from '../api/management';
import { isRecordId } from './workspaceContext';

type QueryRules = Record<string, readonly string[] | 'id'>;

const organizationActions = ['rename', 'archive'];
const memberActions = ['removeMember', 'assign', 'status', 'renameAccount', 'activate', 'reset', 'change'];
const workDecisions = ['approve', 'reject'];
const personalDecisions = ['accept', 'withdraw'];
const audit: QueryRules = { operation: 'id', task: 'id' };
const fixed: Record<string, QueryRules> = {
  '/account/requests': { action: ['create'] },
  '/system/accounts': { action: ['create'] },
  '/system/organizations': { action: ['create'], node: 'id' },
  '/system/registrations': { action: ['create'] },
  '/audit': audit,
  '/system/audit': audit,
  '/organizations': { org: 'id', account: 'id', scope: 'id', action: [...organizationActions, ...memberActions] },
  '/applications': { app: 'id', source: 'id', view: ['settings', 'sources'], action: ['revoke'] },
  '/approvals': { request: 'id', side: ['', 'target', 'source', 'superior', 'system'], decision: [...workDecisions, ...personalDecisions] },
};
const dynamic: [RegExp, QueryRules][] = [
  [/^\/orgs\/[^/]+\/audit$/, audit],
  [/^\/account\/requests\/[^/]+$/, { decision: personalDecisions }],
  [/^\/(orgs\/[^/]+|system)\/approvals\/[^/]+\/[^/]+$/, { decision: workDecisions }],
  [/^\/orgs\/[^/]+$/, { action: ['rename', 'create'] }],
  [/^\/orgs\/[^/]+\/children\/[^/]+$/, { action: [...organizationActions, 'duty'] }],
  [/^\/system\/organizations\/[^/]+$/, { action: [...organizationActions, 'create'] }],
  [/^\/(orgs|system\/organizations)\/[^/]+\/members$/, { action: ['create', 'add'] }],
  [/^\/(orgs|system\/organizations)\/[^/]+\/duties$/, { action: ['change'] }],
  [/^\/orgs\/[^/]+\/grants\/[^/]+$/, { action: ['grant'] }],
  [/^\/(orgs\/[^/]+\/members|system\/organizations\/[^/]+\/members)\/[^/]+$/, { action: memberActions }],
  [/^\/system\/accounts\/[^/]+$/, { action: [...memberActions, 'alias'] }],
  [/^\/system\/registrations\/[^/]+$/, { view: ['settings', 'lifecycle', 'delivery', 'directory', 'sources'] }],
  [/^\/(orgs\/[^/]+\/grants|system\/registrations)\/[^/]+\/sources\/[^/]+$/, { action: ['revoke'] }],
];

export function loginDestination(path: string, search: string) {
  const rules = fixed[path] ?? dynamic.find(([pattern]) => pattern.test(path))?.[1] ?? {};
  const params = new URLSearchParams(search);
  const target = new URLSearchParams();
  for (const [key, rule] of Object.entries(rules)) {
    const value = params.get(key);
    if (value === null) continue;
    const valid = rule === 'id' ? isRecordId(value) || (key === 'scope' && value === EMPTY_ID) : rule.includes(value);
    if (valid) target.set(key, value);
  }
  return target.size ? path + '?' + target : path;
}
