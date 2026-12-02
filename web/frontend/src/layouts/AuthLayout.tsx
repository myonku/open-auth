import type { ReactNode } from 'react';
import Box from '@mui/material/Box';
import Divider from '@mui/material/Divider';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { BRAND_ICON, BRAND_NAME } from '../config/brand';
import { useSessionState } from '../router/session';
import AccountMenu from './AccountMenu';
import AppHeader from './AppHeader';
import { AuthContainer, SignInCard, SignUpCard } from './authTemplate';

export default function AuthLayout({ title, signUp, showAccountMenu = true, children, footer }: {
  title: string;
  signUp?: boolean;
  showAccountMenu?: boolean;
  children: ReactNode;
  footer?: ReactNode;
}) {
  const { t } = useTranslation('auth');
  const session = useSessionState();
  const Card = signUp ? SignUpCard : SignInCard;
  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', height: '100dvh', overflow: 'hidden' }}>
      <AppHeader actions={showAccountMenu && session.status === 'authenticated' && <AccountMenu />} />
      <Box component="main" sx={{ flex: 1, minHeight: 0, overflow: 'auto' }}>
        <AuthContainer>
          <Card variant="outlined">
            <Stack spacing={1}>
              <Stack direction="row" spacing={0.75} sx={{ alignItems: 'center' }}>
                <Box component="img" src={BRAND_ICON} alt="" width={20} height={20} />
                <Typography component="span" variant="body1" sx={{ color: 'primary.main', fontWeight: 700 }}>{BRAND_NAME}</Typography>
              </Stack>
              <Typography component="h1" variant="h4" sx={{ fontSize: 'clamp(2rem, 10vw, 2.15rem)' }}>{title}</Typography>
            </Stack>
            {children}
            {footer && (
              <>
                <Divider><Typography color="text.secondary">{t('alternative')}</Typography></Divider>
                <Box sx={{ display: 'flex', flexDirection: 'column', gap: 2 }}>{footer}</Box>
              </>
            )}
          </Card>
        </AuthContainer>
      </Box>
    </Box>
  );
}
