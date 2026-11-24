import { lazy, Suspense } from 'react';
import { BrowserRouter, Navigate, Outlet, Route, Routes, useLocation } from 'react-router';
import LoginRounded from '@mui/icons-material/LoginRounded';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import IconButton from '@mui/material/IconButton';
import LinearProgress from '@mui/material/LinearProgress';
import Tooltip from '@mui/material/Tooltip';
import { useTheme } from '@mui/material/styles';
import useMediaQuery from '@mui/material/useMediaQuery';
import { useTranslation } from 'react-i18next';
import { pageMeta } from '../config/pageMeta';
import DashboardTheme from '../theme/dashboard/DashboardTheme';
import AccountMenu from '../layouts/AccountMenu';
import AuthLayout from '../layouts/AuthLayout';
import DashboardLayout from '../layouts/DashboardLayout';
import { consoleNavigation, publicNavigation } from '../layouts/navigation';
import SignIn from '../views/auth/SignIn';
import SignOut from '../views/auth/SignOut';
import { ChangePassword, ConfirmEmail, ManageEmail, Recovery, RedeemCredential } from '../views/auth/Credentials';
import Overview from '../views/public/Overview';
import Onboarding from '../views/public/Onboarding';
import { RequireManager, RequireSession, useSession } from './session';

const Register = lazy(() => import('../views/auth/Register'));
const IntegrationDocument = lazy(() => import('../views/public/IntegrationDocument'));
const Account = lazy(() => import('../views/management/Account'));
const Approvals = lazy(() => import('../views/management/Approvals'));
const Organizations = lazy(() => import('../views/management/Organizations'));
const Applications = lazy(() => import('../views/management/Applications'));

function PublicLayout() {
  const { t } = useTranslation('common');
  const theme = useTheme();
  const wide = useMediaQuery(theme.breakpoints.up('sm'));
  const { pathname, hash } = useLocation();
  if (pathname === '/' && hash === '#onboarding') return <Navigate to="/onboarding" replace />;

  const signIn = t('actions.signIn');
  return (
    <DashboardTheme>
      <DashboardLayout navigation={publicNavigation}
        actions={wide ? (
          <Button href="/platform/login" variant="contained" size="small">{signIn}</Button>
        ) : (
          <Tooltip title={signIn}>
            <IconButton aria-label={signIn} href="/platform/login" size="small"><LoginRounded /></IconButton>
          </Tooltip>
        )} />
    </DashboardTheme>
  );
}

function ConsoleLayout() {
  const session = useSession();
  return (
    <DashboardTheme>
      <DashboardLayout navigation={consoleNavigation(session.manager)} actions={<AccountMenu />}>
        <Outlet key={session.me.id + ':' + session.organization} context={session} />
      </DashboardLayout>
    </DashboardTheme>
  );
}

function PrivateCredential({ email }: { email?: boolean }) {
  const { t } = useTranslation(['auth', 'common']);
  const { me, emailCode } = useSession();
  if (me.system_admin) {
    return (
      <AuthLayout title={t('session.deployedCredentialsTitle')}
        footer={<Button href="/account" variant="outlined" fullWidth>{t('common:actions.backToAccount')}</Button>}>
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
          <Route element={<PublicLayout />}>
            <Route index element={<Overview />} />
            <Route path="onboarding" element={<Onboarding />} />
            <Route path="onboarding/guide" element={<IntegrationDocument document="guide" />} />
            <Route path="onboarding/protocol" element={<IntegrationDocument document="protocol" />} />
          </Route>
          <Route path="register" element={<Register />} />
          <Route path="credentials/recovery" element={<Recovery />} />
          <Route path="credentials/action" element={<RedeemCredential />} />
          <Route path="credentials/email-confirm" element={<ConfirmEmail />} />
          <Route element={<RequireSession />}>
            <Route path="credentials/password" element={<PrivateCredential />} />
            <Route path="credentials/email" element={<PrivateCredential email />} />
            <Route element={<ConsoleLayout />}>
              <Route path="account" element={<Account />} />
              <Route path="approvals" element={<Approvals />} />
              <Route element={<RequireManager />}>
                <Route path="organizations" element={<Organizations />} />
                <Route path="applications" element={<Applications />} />
              </Route>
            </Route>
          </Route>
          <Route path="*" element={<AuthLayout title={t('navigation:pages.notFound')}><Button href="/">{t('actions.backToOverview')}</Button></AuthLayout>} />
        </Routes>
      </Suspense>
    </BrowserRouter>
  );
}
