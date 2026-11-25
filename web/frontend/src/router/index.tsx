import { lazy, Suspense } from 'react';
import { BrowserRouter, Link, matchRoutes, Navigate, Outlet, Route, Routes, useLocation } from 'react-router';
import LoginRounded from '@mui/icons-material/LoginRounded';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import IconButton from '@mui/material/IconButton';
import LinearProgress from '@mui/material/LinearProgress';
import Tooltip from '@mui/material/Tooltip';
import { useTheme } from '@mui/material/styles';
import useMediaQuery from '@mui/material/useMediaQuery';
import { useTranslation } from 'react-i18next';
import { Failure } from '../components/common/Feedback';
import { pageMeta } from '../config/pageMeta';
import DashboardTheme from '../theme/dashboard/DashboardTheme';
import AccountMenu from '../layouts/AccountMenu';
import AuthLayout from '../layouts/AuthLayout';
import DashboardLayout from '../layouts/DashboardLayout';
import { dashboardNavigation } from '../layouts/navigation';
import SignIn from '../views/auth/SignIn';
import SignOut from '../views/auth/SignOut';
import { ChangePassword, ConfirmEmail, ManageEmail, Recovery, RedeemCredential } from '../views/auth/Credentials';
import Overview from '../views/public/Overview';
import Onboarding from '../views/public/Onboarding';
import { PlatformSession, useSession, useSessionState } from './session';

const Register = lazy(() => import('../views/auth/Register'));
const IntegrationDocument = lazy(() => import('../views/public/IntegrationDocument'));
const Account = lazy(() => import('../views/management/Account'));
const Approvals = lazy(() => import('../views/management/Approvals'));
const Organizations = lazy(() => import('../views/management/Organizations'));
const Applications = lazy(() => import('../views/management/Applications'));
const Audit = lazy(() => import('../views/management/Audit'));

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

  const signIn = t('actions.signIn');
  const signInAvailable = state.status === 'anonymous' || state.status === 'unavailable';
  return (
    <DashboardTheme>
      <DashboardLayout navigation={dashboardNavigation(session?.manager, state.status === 'anonymous')}
        actions={session ? <AccountMenu /> : signInAvailable && (wide ? (
          <Button href="/platform/login" variant="contained" size="small">{signIn}</Button>
        ) : (
          <Tooltip title={signIn}>
            <IconButton aria-label={signIn} href="/platform/login" size="small"><LoginRounded /></IconButton>
          </Tooltip>
        ))}>
        <Suspense fallback={<LinearProgress aria-label={t('feedback.loadingPage')} />}>
          {pathname === '/' && hash === '#onboarding' ? <Navigate to="/onboarding" replace /> : (
            <Outlet key={session && !publicPage ? session.me.id + ':' + session.organization : undefined} />
          )}
        </Suspense>
      </DashboardLayout>
    </DashboardTheme>
  );
}

function RequireSession() {
  const { t } = useTranslation(['auth', 'common']);
  const { pathname } = useLocation();
  const state = useSessionState();
  if (state.status === 'authenticated') return <Outlet key={state.session.me.id} />;
  if (state.status === 'checking') return <LinearProgress aria-label={t('session.verifying')} />;
  if (state.status === 'unavailable') {
    return <AuthLayout title={t('session.unavailable')}><Failure error={state.error} retry={state.retry} /></AuthLayout>;
  }

  const credentials = pathname.startsWith('/credentials/');
  const target = credentials ? '/account' : pathname;
  return (
    <AuthLayout title={t('session.signInRequired')}
      footer={<Button component={Link} to="/" variant="outlined" fullWidth>{t('common:actions.backToOverview')}</Button>}>
      {credentials && <Alert severity="info">{t('session.credentialsLinkHint')}</Alert>}
      <Button href={'/platform/login?return=' + encodeURIComponent(target)} variant="contained" fullWidth>{t('common:actions.signIn')}</Button>
    </AuthLayout>
  );
}

function RequireManager() {
  const { t } = useTranslation('auth');
  const session = useSession();
  if (!session.manager) return <Alert severity="warning">{t('session.noManagementDuty')}</Alert>;
  return <Outlet />;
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
      <Suspense fallback={<LinearProgress aria-label={t('feedback.loadingPage')} />}>
        <Routes>
          <Route element={<PlatformSession />}>
            <Route element={<Dashboard />}>
              {publicDashboardPages.map(({ path, element }) => <Route key={path} path={path} element={element} />)}
              <Route path="account" element={<Account />} />
              <Route path="approvals" element={<Approvals />} />
              <Route element={<RequireManager />}>
                <Route path="organizations" element={<Organizations />} />
                <Route path="applications" element={<Applications />} />
                <Route path="audit" element={<Audit />} />
              </Route>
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
