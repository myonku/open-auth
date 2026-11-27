import Alert from '@mui/material/Alert';
import BadgeOutlined from '@mui/icons-material/BadgeOutlined';
import Button from '@mui/material/Button';
import { useTranslation } from 'react-i18next';
import { Link, Outlet, useParams } from 'react-router';
import { EMPTY_ID } from '../api/management';
import PageContainer from '../components/common/PageContainer';
import WorkspaceLinks from '../components/common/WorkspaceLinks';
import DialogsProvider from '../hooks/useDialogs/DialogsProvider';
import { useSession } from './session';
import { orgPath, WorkspaceContext } from './workspaceContext';

export function ScopeUnavailable({ organization = false }: { organization?: boolean }) {
  const { t } = useTranslation('navigation');
  const { me } = useSession();
  const destination = organization && me.duties.length
    ? { path: '/orgs', title: t('pages.orgWorkspace') }
    : { path: '/account', title: t('pages.account') };
  return (
    <PageContainer title={t('scope.unavailable')}>
      <Alert severity="warning" action={<Button color="inherit" component={Link} to={destination.path}>{destination.title}</Button>}>
        {t(organization ? 'scope.noDuty' : 'scope.systemOnly')}
      </Alert>
    </PageContainer>
  );
}

export function OrganizationPicker() {
  const { t } = useTranslation('navigation');
  const { me } = useSession();
  if (!me.duties.length) return <ScopeUnavailable organization />;
  const title = t('pages.orgWorkspace');
  return (
    <PageContainer title={title} breadcrumbs={[{ title }]}>
      <WorkspaceLinks items={me.duties.map((duty) => ({
        title: duty.name, path: orgPath(duty.organization_id), icon: <BadgeOutlined fontSize="small" />,
        description: t('scope.administrator'),
      }))} />
    </PageContainer>
  );
}

export function OrganizationWorkspace() {
  const { me } = useSession();
  const { actingOrgId } = useParams();
  const duty = me.duties.find((relation) => relation.organization_id === actingOrgId?.toLowerCase());
  if (!duty) return <ScopeUnavailable organization />;
  return (
    <WorkspaceContext.Provider value={{ kind: 'organization', root: orgPath(duty.organization_id), actingOrgId: duty.organization_id, name: duty.name }}>
      <DialogsProvider key={duty.organization_id}><Outlet /></DialogsProvider>
    </WorkspaceContext.Provider>
  );
}

export function SystemWorkspace() {
  const { me } = useSession();
  if (!me.system_admin) return <ScopeUnavailable />;
  return (
    <WorkspaceContext.Provider value={{ kind: 'system', root: '/system', actingOrgId: EMPTY_ID }}>
      <DialogsProvider><Outlet /></DialogsProvider>
    </WorkspaceContext.Provider>
  );
}
