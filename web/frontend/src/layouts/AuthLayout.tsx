import type { ReactNode } from 'react';
import Box from '@mui/material/Box';
import Divider from '@mui/material/Divider';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import AppHeader from './AppHeader';
import { AuthContainer, SignInCard, SignUpCard } from './authTemplate';

export default function AuthLayout({ title, signUp, children, footer }: {
  title: string;
  signUp?: boolean;
  children: ReactNode;
  footer?: ReactNode;
}) {
  const { t } = useTranslation('auth');
  const Card = signUp ? SignUpCard : SignInCard;
  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', height: '100dvh', overflow: 'hidden' }}>
      <AppHeader />
      <Box component="main" sx={{ flex: 1, minHeight: 0, overflow: 'auto' }}>
        <AuthContainer>
          <Card variant="outlined">
            <Typography component="h1" variant="h4" sx={{ width: '100%', fontSize: 'clamp(2rem, 10vw, 2.15rem)' }}>
              {title}
            </Typography>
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
