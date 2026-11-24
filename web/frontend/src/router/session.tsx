import { useState } from 'react';
import { Outlet, useOutletContext, useLocation } from 'react-router';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import LinearProgress from '@mui/material/LinearProgress';
import { useTranslation } from 'react-i18next';
import { ApiError } from '../api/client';
import { EMPTY_ID, type Me } from '../api/management';
import { Failure } from '../components/common/Feedback';
import { useResource } from '../hooks/useResource';
import useMailCode from '../hooks/useMailCode';
import AuthLayout from '../layouts/AuthLayout';

interface Session {
  me: Me;
  organization: string;
  manager: boolean;
  emailCode: string;
  selectOrganization: (id: string) => void;
  reload: () => void;
}

export function useSession() {
  return useOutletContext<Session>();
}

export function RequireSession() {
  const { t } = useTranslation(['auth', 'common']);
  const { pathname } = useLocation();
  const current = useResource<Me>('/management/me');
  const emailCode = useMailCode(pathname === '/credentials/email');
  const [organization, setOrganization] = useState('');
  if (current.error) {
    if (current.error instanceof ApiError && current.error.status === 401) {
      const credentials = pathname.startsWith('/credentials/');
      const target = credentials ? '/account' : pathname;
      return (
        <AuthLayout title={t('session.signInRequired')}
          footer={<Button href="/" variant="outlined" fullWidth>{t('common:actions.backToOverview')}</Button>}>
          {credentials && <Alert severity="info">{t('session.credentialsLinkHint')}</Alert>}
          <Button href={'/platform/login?return=' + encodeURIComponent(target)} variant="contained" fullWidth>{t('common:actions.signIn')}</Button>
        </AuthLayout>
      );
    }
    return <AuthLayout title={t('session.unavailable')}><Failure error={current.error} retry={current.reload} /></AuthLayout>;
  }
  const me = current.data;
  if (!me) return <LinearProgress aria-label={t('session.verifying')} />;

  const activeOrganization = me.duties.find((duty) => duty.organization_id === organization) ?? me.duties[0];
  const session: Session = {
    me,
    emailCode,
    organization: activeOrganization?.organization_id ?? EMPTY_ID,
    manager: me.system_admin || me.duties.length > 0,
    selectOrganization: setOrganization,
    reload: current.reload,
  };
  return <Outlet context={session} />;
}

export function RequireManager() {
  const { t } = useTranslation('auth');
  const session = useSession();
  if (!session.manager) return <Alert severity="warning">{t('session.noManagementDuty')}</Alert>;
  return <Outlet context={session} />;
}
