import { useCallback } from 'react';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import { useTranslation } from 'react-i18next';
import { Link, Navigate, useLocation } from 'react-router';
import { ApiError, get } from '../api/client';
import { EMPTY_ID, scoped, type Application, type Approval, type Me, type Source } from '../api/management';
import { Resource } from '../components/common/Feedback';
import PageContainer from '../components/common/PageContainer';
import { recordPath } from '../components/common/RecordPage';
import { useResource } from '../hooks/useResource';
import { loginDestination } from './loginDestination';
import { useSession } from './session';
import { isRecordId, orgPath } from './workspaceContext';

type Page = 'organizations' | 'applications' | 'approvals' | 'audit';

const systemPages: Record<Page, string> = {
  organizations: '/system/organizations',
  applications: '/system/registrations',
  approvals: '/system/approvals',
  audit: '/system/audit',
};
const orgPages: Record<Page, string> = { organizations: '', applications: '/grants', approvals: '/approvals', audit: '/audit' };

export default function Legacy({ page }: { page: Page }) {
  const { t } = useTranslation('navigation');
  const { search } = useLocation();
  const { me } = useSession();
  const load = useCallback((query: string, signal: AbortSignal) => resolvePath(page, query, me, signal), [me, page]);
  const query = useResource<string | null>(search || null, load);
  const personal = page === 'approvals' ? '/account/requests' : '/account';
  const fallback = me.system_admin ? systemPages[page] : me.duties.length ? '/orgs' : personal;
  if (!search && (me.system_admin || !me.duties.length)) return <Navigate to={fallback} replace />;
  if (!search && me.duties.length === 1) return <Navigate to={orgPath(me.duties[0].organization_id) + orgPages[page]} replace />;
  const title = !search ? t('scope.chooseOrganization') : t('scope.unavailable');
  return (
    <PageContainer title={title} onRefresh={search ? query.reload : undefined}>
      {!search ? <Stack spacing={1} sx={{ alignItems: 'flex-start' }}>
        {me.duties.map((duty) => <Button key={duty.id} component={Link} to={orgPath(duty.organization_id) + orgPages[page]}>
          {duty.name}
        </Button>)}
        {page === 'approvals' && <Button component={Link} to={personal}>{t('pages.personalRequests')}</Button>}
      </Stack> : (
        <Resource query={query} loadingShape="fields">{(target) => target ? <Navigate to={target} replace /> : (
          <Alert severity="warning" action={<Button component={Link} color="inherit" to={fallback}>
            {t(me.system_admin ? 'pages.system' : me.duties.length ? 'pages.orgWorkspace' : 'pages.account')}
          </Button>}>{t('scope.oldLinkUnavailable')}</Alert>
        )}</Resource>
      )}
    </PageContainer>
  );
}

async function available<T>(path: string, signal: AbortSignal) {
  try {
    return await get<T>(path, signal);
  } catch (error) {
    if (error instanceof ApiError && (error.status === 403 || error.status === 404)) return undefined;
    throw error;
  }
}

async function resolvePath(page: Page, search: string, me: Me, signal: AbortSignal) {
  const params = new URLSearchParams(search);
  const destination = loginDestination('/' + page, search);
  const safe = new URLSearchParams(destination.split('?')[1]);
  const scopes = me.system_admin ? [EMPTY_ID] : me.duties.map((duty) => duty.organization_id);
  const root = (scope: string) => me.system_admin ? systemPages[page] : orgPath(scope) + orgPages[page];
  const withParameter = (path: string, key: string) => {
    const value = safe.get(key);
    return value ? recordPath(path, { [key]: value }) : path;
  };
  const id = (name: string) => safe.get(name)?.toLowerCase();

  switch (page) {
    case 'organizations': {
      const account = id('account');
      const org = id('org');
      if (isRecordId(org)) {
        if (me.system_admin) return withParameter(root(EMPTY_ID) + '/' + org, 'action');
        if (scopes.includes(org)) return withParameter(orgPath(org), 'action');
        for (const scope of scopes) {
          if (await available(scoped('organizations/' + org, scope), signal)) {
            return withParameter(root(scope) + '/children/' + org, 'action');
          }
        }
      } else if (isRecordId(account)) {
        const explicit = id('scope');
        if (params.has('scope') && (!explicit || (!me.system_admin && !scopes.includes(explicit)))) return null;
        for (const scope of explicit ? [explicit] : scopes) {
          if (await available(scoped('accounts/' + account, scope), signal)) {
            const list = me.system_admin ? (scope === EMPTY_ID ? '/system/accounts' : '/system/organizations/' + scope + '/members')
              : orgPath(scope) + '/members';
            return withParameter(list + '/' + account, 'action');
          }
        }
      }
      return null;
    }
    case 'approvals': {
      const request = id('request');
      if (!isRecordId(request)) return null;
      const side = safe.get('side');
      if (params.has('side') && side === null) return null;
      if (!side) {
        const personal = await get<Approval[]>(scoped('requests', EMPTY_ID, { view: 'personal', request_id: request }), signal);
        if (personal.length) return withParameter('/account/requests/' + request, 'decision');
      }
      for (const scope of scopes) {
        const work = await available<Approval[]>(scoped('requests', scope, { view: 'work', request_id: request }), signal);
        const step = side ? work?.find((row) => row.side === side) : work?.length === 1 ? work[0] : undefined;
        if (step) return withParameter(root(scope) + '/' + request + '/' + step.side, 'decision');
      }
      return null;
    }
    case 'applications': {
      const app = id('app');
      const source = id('source');
      const view = safe.get('view');
      if (!isRecordId(app) || (view === 'settings' && !me.system_admin) || (params.has('source') && !isRecordId(source))) return null;
      for (const scope of scopes) {
        const registrations = await available<Application[]>(scoped('registrations', scope, { registration_id: app }), signal);
        if (!registrations?.length) continue;
        const path = root(scope) + '/' + app;
        if (!source) return me.system_admin ? withParameter(path, 'view') : path;
        const rows = await available<Source[]>(scoped('registrations/' + app + '/sources', scope, { source_id: source }), signal);
        if (rows?.length) return withParameter(path + '/sources/' + source, 'action');
      }
      return null;
    }
    case 'audit': {
      const operation = id('operation');
      const task = id('task');
      if (!isRecordId(operation) || (params.has('task') && !isRecordId(task))) return null;
      for (const scope of scopes) {
        if (!await available(scoped('operations/' + operation, scope, { view: 'work' }), signal)) continue;
        if (task) {
          const detail = await available<{ operation_id: string }>(scoped('tasks/' + task, scope), signal);
          if (detail?.operation_id !== operation) continue;
        }
        return recordPath(root(scope), { operation, ...(task && { task }) });
      }
      return null;
    }
  }
}
