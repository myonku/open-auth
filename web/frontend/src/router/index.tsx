import { lazy, Suspense } from 'react';
import { BrowserRouter, Link, matchPath, matchRoutes, Navigate, Outlet, Route, Routes, useLocation } from 'react-router';
import LoginRounded from '@mui/icons-material/LoginRounded';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import IconButton from '@mui/material/IconButton';
import Tooltip from '@mui/material/Tooltip';
import { useTheme } from '@mui/material/styles';
import useMediaQuery from '@mui/material/useMediaQuery';
import { useTranslation } from 'react-i18next';
import { Failure } from '../components/common/Feedback';
import { PageSkeleton } from '../components/common/PageContainer';
import { WorkspaceLinksSkeleton } from '../components/common/WorkspaceLinks';
import { pageMeta } from '../config/pageMeta';
import DashboardTheme from '../theme/dashboard/DashboardTheme';
import AccountMenu from '../layouts/AccountMenu';
import DutyMenu from '../layouts/DutyMenu';
import MessageButton from '../layouts/MessageButton';
import AuthLayout from '../layouts/AuthLayout';
import DashboardLayout from '../layouts/DashboardLayout';
import { dashboardNavigation } from '../layouts/navigation';
import SignIn from '../views/auth/SignIn';
import SignOut from '../views/auth/SignOut';
import { ChangePassword, ConfirmEmail, ManageEmail, Recovery, RedeemCredential } from '../views/auth/Credentials';
import Overview from '../views/public/Overview';
import Onboarding from '../views/public/Onboarding';
import { PlatformSession, useSession, useSessionState } from './session';
import { OrganizationPicker, OrganizationWorkspace, SystemWorkspace } from './workspaces';
import { loginDestination } from './loginDestination';

const Register = lazy(() => import('../views/auth/Register'));
const IntegrationDocument = lazy(() => import('../views/public/IntegrationDocument'));
const Account = lazy(() => import('../views/management/Account'));
const OrganizationBrowser = lazy(() => import('../views/management/OrganizationBrowser'));
const PersonalApplications = lazy(() => import('../views/management/PersonalApplications'));
const Approvals = lazy(() => import('../views/management/Approvals'));
const ActivationQueue = lazy(() => import('../views/management/ActivationQueue'));
const Messages = lazy(() => import('../views/management/Messages'));
const SystemHome = lazy(() => import('../views/management/SystemHome'));
const Organizations = lazy(() => import('../views/management/Organizations'));
const Members = lazy(() => import('../views/management/Members'));
const Duties = lazy(() => import('../views/management/Duties'));
const Applications = lazy(() => import('../views/management/Applications'));
const Audit = lazy(() => import('../views/management/Audit'));
const Legacy = lazy(() => import('./legacy'));

const publicDashboardPages = [
  { path: '/', element: <Overview /> },
  { path: 'onboarding', element: <Onboarding /> },
  { path: 'onboarding/guide', element: <IntegrationDocument document="guide" /> },
  { path: 'onboarding/protocol', element: <IntegrationDocument document="protocol" /> },
];

function Dashboard() {
  const { t } = useTranslation('common');
  const theme = useTheme();
  const wide = useMediaQuery(theme.breakpoints.up('sm'));
  const { pathname, hash } = useLocation();
  const state = useSessionState();
  const publicPage = matchRoutes(publicDashboardPages, pathname) !== null;
  const session = state.status === 'authenticated' ? state.session : undefined;
  if (!publicPage && !session) return <RequireSession />;

  const acting = matchPath('/orgs/:actingOrgId/*', pathname)?.params.actingOrgId?.toLowerCase();
  const authorized = session?.me.duties.some((duty) => duty.organization_id === acting);
  const navigation = dashboardNavigation(session?.me, session?.actingOrgId, state.status === 'anonymous');
  const scope = authorized ? 'organization' : session?.me.system_admin && matchPath('/system/*', pathname) ? 'system' : undefined;
  const systemLinks = matchPath('/system', pathname) ? navigation.find((group) => group.id === 'system')?.items : undefined;
  const signIn = t('actions.signIn');
  const signInAvailable = state.status === 'anonymous' || state.status === 'unavailable';
  return (
    <DashboardTheme>
      <DashboardLayout navigation={navigation}
        actions={session ? <><DutyMenu /><MessageButton key={session.me.navigation_scope} /><AccountMenu /></> : signInAvailable && (wide ? (
          <Button href="/platform/login" variant="contained" size="small">{signIn}</Button>
        ) : (
          <Tooltip title={signIn}>
            <IconButton aria-label={signIn} href="/platform/login" size="small"><LoginRounded /></IconButton>
          </Tooltip>
        ))}>
        <Suspense fallback={<PageSkeleton label={t('feedback.loadingPage')} scope={scope}>
          {systemLinks && <WorkspaceLinksSkeleton count={systemLinks.length} />}
        </PageSkeleton>}>
          {pathname === '/' && hash === '#onboarding' ? <Navigate to="/onboarding" replace /> : (
            <Outlet key={session && !publicPage ? session.me.navigation_scope : undefined} />
          )}
        </Suspense>
      </DashboardLayout>
    </DashboardTheme>
  );
}

function RequireSession() {
  const { t } = useTranslation(['auth', 'common']);
  const { pathname, search } = useLocation();
  const state = useSessionState();
  if (state.status === 'authenticated') return <Outlet key={state.session.me.id} />;
  if (state.status === 'checking') return <PageSkeleton label={t('session.verifying')} />;
  if (state.status === 'unavailable') {
    return <AuthLayout title={t('session.unavailable')}><Failure error={state.error} retry={state.retry} /></AuthLayout>;
  }

  const credentials = pathname.startsWith('/credentials/');
  const target = credentials ? '/account' : loginDestination(pathname, search);
  return (
    <AuthLayout title={t('session.signInRequired')}
      footer={<Button component={Link} to="/" variant="outlined" fullWidth>{t('common:actions.backToOverview')}</Button>}>
      {credentials && <Alert severity="info">{t('session.credentialsLinkHint')}</Alert>}
      <Button href={'/platform/login?return=' + encodeURIComponent(target)} variant="contained" fullWidth>{t('common:actions.signIn')}</Button>
    </AuthLayout>
  );
}

function PrivateCredential({ email }: { email?: boolean }) {
  const { t } = useTranslation(['auth', 'common']);
  const { me, emailCode } = useSession();
  if (me.system_admin) {
    return (
      <AuthLayout title={t('session.deployedCredentialsTitle')}
        footer={<Button component={Link} to="/account" variant="outlined" fullWidth>{t('common:actions.backToAccount')}</Button>}>
        <Alert severity="info">{t('session.deployedCredentialsHint')}</Alert>
      </AuthLayout>
    );
  }
  return email ? <ManageEmail email={me.email} code={emailCode} /> : <ChangePassword />;
}

export default function AppRoutes() {
  const { t } = useTranslation(['common', 'navigation']);
  if (pageMeta('login-interaction')) return <SignIn />;
  if (pageMeta('logout-confirmation')) return <SignOut />;

  return (
    <BrowserRouter>
      <Suspense fallback={<PageSkeleton label={t('feedback.loadingPage')} />}>
        <Routes>
          <Route element={<PlatformSession />}>
            <Route element={<Dashboard />}>
              {publicDashboardPages.map(({ path, element }) => <Route key={path} path={path} element={element} />)}
              <Route path="account" element={<Account />} />
              <Route path="account/requests/:requestId?" element={<Approvals />} />
              <Route path="account/messages/:messageId?" element={<Messages />} />
              <Route path="account/organizations/:orgId?">
                <Route index element={<OrganizationBrowser />} />
                <Route path="members" element={<OrganizationBrowser />} />
              </Route>
              <Route path="account/applications" element={<PersonalApplications />} />
              <Route path="orgs" element={<OrganizationPicker />} />
              <Route path="orgs/:actingOrgId" element={<OrganizationWorkspace />}>
                <Route index element={<Organizations />} />
                <Route path="children/:childOrgId" element={<Organizations />} />
                <Route path="members/:accountId?" element={<Members />} />
                <Route path="duties" element={<Duties />} />
                <Route path="approvals" element={<Approvals />} />
                <Route path="approvals/accounts" element={<ActivationQueue />} />
                <Route path="approvals/:requestId/:side" element={<Approvals />} />
                <Route path="grants/:registrationId?">
                  <Route index element={<Applications />} />
                  <Route path="sources/:sourceId" element={<Applications />} />
                </Route>
                <Route path="audit" element={<Audit />} />
              </Route>
              <Route path="system" element={<SystemWorkspace />}>
                <Route index element={<SystemHome />} />
                <Route path="organizations/:orgId?">
                  <Route index element={<Organizations />} />
                  <Route path="members/:accountId?" element={<Members />} />
                  <Route path="duties" element={<Duties />} />
                </Route>
                <Route path="accounts/:accountId?" element={<Members />} />
                <Route path="approvals" element={<Approvals />} />
                <Route path="approvals/accounts" element={<ActivationQueue />} />
                <Route path="approvals/:requestId/:side" element={<Approvals />} />
                <Route path="registrations/:registrationId?">
                  <Route index element={<Applications />} />
                  <Route path="sources/:sourceId" element={<Applications />} />
                </Route>
                <Route path="audit" element={<Audit />} />
              </Route>
              {(['organizations', 'applications', 'approvals', 'audit'] as const).map((page) => (
                <Route key={page} path={page} element={<Legacy page={page} />} />
              ))}
            </Route>
            <Route path="register" element={<Register />} />
            <Route path="credentials/recovery" element={<Recovery />} />
            <Route path="credentials/action" element={<RedeemCredential />} />
            <Route path="credentials/email-confirm" element={<ConfirmEmail />} />
            <Route element={<RequireSession />}>
              <Route path="credentials/password" element={<PrivateCredential />} />
              <Route path="credentials/email" element={<PrivateCredential email />} />
            </Route>
          </Route>
          <Route path="*" element={<AuthLayout title={t('navigation:pages.notFound')}><Button href="/">{t('actions.backToOverview')}</Button></AuthLayout>} />
        </Routes>
      </Suspense>
    </BrowserRouter>
  );
}
